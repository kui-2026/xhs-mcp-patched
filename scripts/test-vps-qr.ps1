$ErrorActionPreference = 'Stop'
if (Get-NetTCPConnection -LocalPort 18061 -State Listen -ErrorAction SilentlyContinue) { throw '18061 already in use; nothing started' }
Add-Type -AssemblyName System.Drawing
$d = Join-Path $env:TEMP ('xhs-qr-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $d | Out-Null
$z = Join-Path $d 'test.zip'
Write-Host 'Downloading the verified test build...'
curl.exe -fsSL --max-time 60 -o $z 'https://nightly.link/kui-2026/xhs-mcp-patched/actions/artifacts/16298068741.zip'
if ($LASTEXITCODE -ne 0 -or (Get-FileHash -LiteralPath $z -Algorithm SHA256).Hash -ne 'e5ddc65ff2d668a9d456adf32f7a3a2871aabde49a7991852a04a240f0a534f5') { throw 'Download or checksum failed' }
Expand-Archive -LiteralPath $z -DestinationPath $d
$oldP=$env:XHS_USER_DATA_DIR; $oldC=$env:COOKIES_PATH; $oldE=$env:XHS_LOGIN_STATUS_ENTRY
$p=$null; $stage='Startup'; $bg=[Console]::BackgroundColor
$base='http://127.0.0.1:18061'
try {
    $env:XHS_USER_DATA_DIR=Join-Path $d 'chrome-profile'
    $env:COOKIES_PATH=Join-Path $d 'cookies.json'
    $env:XHS_LOGIN_STATUS_ENTRY='login'
    $p=Start-Process -FilePath (Join-Path $d 'xiaohongshu-mcp-windows-amd64-patched.exe') -WorkingDirectory $d -ArgumentList '-headless=true','-port=127.0.0.1:18061' -RedirectStandardOutput (Join-Path $d 'stdout.log') -RedirectStandardError (Join-Path $d 'stderr.log') -PassThru
    $ok=$false
    for ($i=0; $i -lt 12; $i++) {
        if ($p.HasExited) { break }
        try { $ok=(Invoke-RestMethod "$base/health" -TimeoutSec 2).success } catch {}
        if ($ok) { break }
        Start-Sleep -Seconds 1
    }
    if (-not $ok) { throw 'Test service did not start' }
    $stage='QR'
    Write-Host 'Requesting official login QR...'
    $q=(Invoke-RestMethod "$base/api/v1/login/qrcode" -TimeoutSec 50).data
    if ($q.img -notmatch '^data:image/png;base64,(.+)$') { throw 'No QR image returned' }
    $stream=[IO.MemoryStream]::new([Convert]::FromBase64String($Matches[1]))
    try {
        $img=[Drawing.Bitmap]::new($stream)
        try {
            $x0=$img.Width; $y0=$img.Height; $x1=-1; $y1=-1
            for ($y=0; $y -lt $img.Height; $y++) {
                for ($x=0; $x -lt $img.Width; $x++) {
                    if ($img.GetPixel($x,$y).GetBrightness() -lt 0.5) {
                        $x0=[Math]::Min($x0,$x); $y0=[Math]::Min($y0,$y)
                        $x1=[Math]::Max($x1,$x); $y1=[Math]::Max($y1,$y)
                    }
                }
            }
            if ($x1 -lt $x0) { throw 'QR image was blank' }
            $u=$x0
            while ($u -le $x1 -and $img.GetPixel($u,$y0).GetBrightness() -lt 0.5) { $u++ }
            if ($u -eq $x0) { throw 'Could not read QR image' }
            $n=21+4*[int][Math]::Round((7.0*($x1-$x0+1)/($u-$x0)-21)/4)
            if ($n -lt 21 -or $n -gt 177 -or 2*($n+8) -ge [Console]::WindowWidth) { throw 'QR could not fit in this console' }
            $sx=($x1-$x0+1)/[double]$n; $sy=($y1-$y0+1)/[double]$n
            for ($y=-4; $y -lt ($n+4); $y++) {
                for ($x=-4; $x -lt ($n+4); $x++) {
                    $dark=$false
                    if ($x -ge 0 -and $x -lt $n -and $y -ge 0 -and $y -lt $n) {
                        $px=$x0+[int][Math]::Floor(($x+0.5)*$sx)
                        $py=$y0+[int][Math]::Floor(($y+0.5)*$sy)
                        $dark=$img.GetPixel($px,$py).GetBrightness() -lt 0.5
                    }
                    if ($dark) { [Console]::BackgroundColor='Black' } else { [Console]::BackgroundColor='White' }
                    [Console]::Write('  ')
                }
                [Console]::WriteLine()
            }
        } finally { $img.Dispose() }
    } finally { [Console]::BackgroundColor=$bg; $stream.Dispose() }
    $stage='Scan'
    Write-Host 'Scan with Xiaohongshu and confirm on your phone.'
    $until=(Get-Date).AddSeconds(215)
    while (-not (Test-Path -LiteralPath $env:COOKIES_PATH) -and (Get-Date) -lt $until) { Start-Sleep -Seconds 2 }
    if (-not (Test-Path -LiteralPath $env:COOKIES_PATH)) { throw 'Login not confirmed before timeout' }
    Clear-Host
    Write-Host 'Scan: confirmed. Testing search...'
    Start-Sleep -Seconds 3
    $stage='Search'
    $r=Invoke-RestMethod "$base/api/v1/feeds/search?keyword=Switch" -TimeoutSec 65
    "Search: success=$($r.success) count=$($r.data.count)"
} catch {
    $m=[regex]::Match([string]$_.ErrorDetails.Message,'\[[A-Z_]+\]')
    if ($m.Success) { "${stage}: $($m.Value)" } else { "${stage}: $($_.Exception.Message)" }
} finally {
    [Console]::BackgroundColor=$bg
    if ($p -and -not $p.HasExited) { Stop-Process -InputObject $p -ErrorAction SilentlyContinue }
    $env:XHS_USER_DATA_DIR=$oldP; $env:COOKIES_PATH=$oldC; $env:XHS_LOGIN_STATUS_ENTRY=$oldE
    "Test folder: $d"
}
