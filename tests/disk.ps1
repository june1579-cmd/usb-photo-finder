# 시험용 드라이브 X: 를 파일 하나로 만들어 끼운다. 관리자 권한이 필요하다.
#   tests/disk.ps1 exfat        만들어 끼우기 (exfat, fat32, ntfs)
#   tests/disk.ps1 exfat -Off   빼기
param([string]$fs, [switch]$Off)
$image = "$env:RUNNER_TEMP\$fs.vhdx"; $script = "$env:RUNNER_TEMP\disk.txt"
if ($Off) { "select vdisk file=`"$image`"`ndetach vdisk" | Set-Content $script -Encoding ascii }
else {
  @"
create vdisk file="$image" maximum=6000 type=expandable
select vdisk file="$image"
attach vdisk
create partition primary
format fs=$fs quick label=TESTDISK
assign letter=X
"@ | Set-Content $script -Encoding ascii
}
$said = diskpart /s $script
if ($LASTEXITCODE) { $said; throw "diskpart $fs" }
if (!$Off) { Get-Volume X | Format-Table DriveLetter, FileSystemLabel, FileSystemType, Size -AutoSize | Out-Host }
