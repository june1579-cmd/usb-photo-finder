# 시험용 드라이브 X:(exFAT, 정리할 곳)와 Y:(NTFS, 백업)를 파일로 만들어 끼운다. 관리자 권한이 필요하다.
#   tests/disks.ps1        만들어 끼우기
#   tests/disks.ps1 -Off   빼기
param([switch]$Off)
foreach ($d in @(@('X', 'exfat', 'PHOTOS'), @('Y', 'ntfs', 'BACKUP'))) {
  $image = "$env:RUNNER_TEMP\sortbox_$($d[0]).vhdx"; $script = "$env:RUNNER_TEMP\disk.txt"
  if ($Off) { "select vdisk file=`"$image`"`ndetach vdisk" | Set-Content $script -Encoding ascii }
  else {
    Remove-Item $image -ErrorAction SilentlyContinue
    @"
create vdisk file="$image" maximum=9000 type=expandable
select vdisk file="$image"
attach vdisk
create partition primary
format fs=$($d[1]) quick label=$($d[2])
assign letter=$($d[0])
"@ | Set-Content $script -Encoding ascii
  }
  $said = diskpart /s $script
  if ($LASTEXITCODE) { $said; throw "diskpart $($d[0])" }
}
if (!$Off) { Get-Volume X, Y | Format-Table DriveLetter, FileSystemLabel, FileSystemType, Size -AutoSize | Out-Host }
