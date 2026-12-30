import AVFoundation
import ImageIO
import UIKit
import UniformTypeIdentifiers

/// 시험용 라이브 포토 한 쌍을 만든다. 사진과 동영상에 같은 번호를 적어 두면 사진 앱이 라이브 포토로 받아들인다.
enum LiveMaker {
    static func make(in dir: URL, name: String, when: Date) async throws -> (photo: URL, video: URL) {
        let id = UUID().uuidString, size = CGSize(width: 720, height: 960), photo = dir.appending(path: name + ".JPG"), video = dir.appending(path: name + ".MOV")
        for u in [photo, video] { try? FileManager.default.removeItem(at: u) }
        func picture(_ k: CGFloat) -> UIImage {
            let f = UIGraphicsImageRendererFormat(); f.scale = 1
            return UIGraphicsImageRenderer(size: size, format: f).image { c in
                UIColor(red: 0.55, green: 0.8, blue: 0.9, alpha: 1).setFill(); c.fill(CGRect(origin: .zero, size: size))
                UIColor(red: 0.05, green: 0.4, blue: 0.45, alpha: 1).setFill(); c.fill(CGRect(x: 0, y: 520, width: 720, height: 440))
                UIColor.white.setFill(); c.cgContext.fillEllipse(in: CGRect(x: 120 + 300 * k, y: 200, width: 130, height: 130))
            }
        }
        let form = DateFormatter()
        form.locale = Locale(identifier: "en_US_POSIX"); form.dateFormat = "yyyy:MM:dd HH:mm:ss"; form.timeZone = TimeZone(secondsFromGMT: 9 * 3600)
        let text = form.string(from: when)
        let d = CGImageDestinationCreateWithURL(photo as CFURL, UTType.jpeg.identifier as CFString, 1, nil)!
        CGImageDestinationAddImage(d, picture(0.5).cgImage!, [kCGImagePropertyMakerAppleDictionary: ["17": id], kCGImagePropertyExifDictionary: [kCGImagePropertyExifDateTimeOriginal: text, kCGImagePropertyExifOffsetTimeOriginal: "+09:00", kCGImagePropertyExifDateTimeDigitized: text]] as CFDictionary)
        guard CGImageDestinationFinalize(d) else { throw CocoaError(.fileWriteUnknown) }

        let w = try AVAssetWriter(outputURL: video, fileType: .mov)
        let mark = AVMutableMetadataItem()
        mark.key = "com.apple.quicktime.content.identifier" as NSString; mark.keySpace = .quickTimeMetadata; mark.value = id as NSString; mark.dataType = "com.apple.metadata.datatype.UTF-8"
        w.metadata = [mark]
        let v = AVAssetWriterInput(mediaType: .video, outputSettings: [AVVideoCodecKey: AVVideoCodecType.h264, AVVideoWidthKey: 720, AVVideoHeightKey: 960])
        let pixels = AVAssetWriterInputPixelBufferAdaptor(assetWriterInput: v, sourcePixelBufferAttributes: [kCVPixelBufferPixelFormatTypeKey as String: kCVPixelFormatType_32ARGB, kCVPixelBufferWidthKey as String: 720, kCVPixelBufferHeightKey as String: 960])
        var desc: CMFormatDescription?
        CMMetadataFormatDescriptionCreateWithMetadataSpecifications(allocator: nil, metadataType: kCMMetadataFormatType_Boxed, metadataSpecifications: [[kCMMetadataFormatDescriptionMetadataSpecificationKey_Identifier: "mdta/com.apple.quicktime.still-image-time", kCMMetadataFormatDescriptionMetadataSpecificationKey_DataType: "com.apple.metadata.datatype.int8"]] as CFArray, formatDescriptionOut: &desc)
        let still = AVAssetWriterInputMetadataAdaptor(assetWriterInput: AVAssetWriterInput(mediaType: .metadata, outputSettings: nil, sourceFormatHint: desc))
        w.add(v); w.add(still.assetWriterInput)
        w.startWriting(); w.startSession(atSourceTime: .zero)
        let point = AVMutableMetadataItem()
        point.key = "com.apple.quicktime.still-image-time" as NSString; point.keySpace = .quickTimeMetadata; point.value = 0 as NSNumber; point.dataType = "com.apple.metadata.datatype.int8"
        still.append(AVTimedMetadataGroup(items: [point], timeRange: CMTimeRange(start: CMTime(value: 1, timescale: 2), duration: CMTime(value: 1, timescale: 30))))
        for i in 0..<45 {
            while !v.isReadyForMoreMediaData { try await Task.sleep(for: .milliseconds(5)) }
            var b: CVPixelBuffer?
            CVPixelBufferPoolCreatePixelBuffer(nil, pixels.pixelBufferPool!, &b)
            CVPixelBufferLockBaseAddress(b!, [])
            let c = CGContext(data: CVPixelBufferGetBaseAddress(b!), width: 720, height: 960, bitsPerComponent: 8, bytesPerRow: CVPixelBufferGetBytesPerRow(b!), space: CGColorSpaceCreateDeviceRGB(), bitmapInfo: CGImageAlphaInfo.noneSkipFirst.rawValue)!
            c.draw(picture(CGFloat(i) / 44).cgImage!, in: CGRect(origin: .zero, size: size))
            CVPixelBufferUnlockBaseAddress(b!, [])
            pixels.append(b!, withPresentationTime: CMTime(value: CMTimeValue(i), timescale: 30))
        }
        v.markAsFinished(); still.assetWriterInput.markAsFinished()
        await w.finishWriting()
        guard w.status == .completed else { throw w.error ?? CocoaError(.fileWriteUnknown) }
        return (photo, video)
    }
}
