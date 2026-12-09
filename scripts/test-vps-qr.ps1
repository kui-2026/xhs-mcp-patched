param(
    [Parameter(Mandatory=$true)][ValidatePattern('^\d+$')][string]$ArtifactId,
    [Parameter(Mandatory=$true)][ValidatePattern('^[a-fA-F0-9]{64}$')][string]$ArtifactSha256
)
$ErrorActionPreference = 'Stop'
if (Get-NetTCPConnection -LocalPort 18061 -State Listen -ErrorAction SilentlyContinue) { throw '18061 already in use; nothing started' }
Add-Type -AssemblyName System.Drawing
$d = Join-Path $env:TEMP ('xhs-qr-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $d | Out-Null
$z = Join-Path $d 'test.zip'
Write-Host 'Downloading the verified test build...'
curl.exe -fsSL --max-time 60 -o $z "https://nightly.link/kui-2026/xhs-mcp-patched/actions/artifacts/$ArtifactId.zip"
if ($LASTEXITCODE -ne 0 -or (Get-FileHash -LiteralPath $z -Algorithm SHA256).Hash -ne $ArtifactSha256) { throw 'Download or checksum failed' }
Expand-Archive -LiteralPath $z -DestinationPath $d
$oldP=$env:XHS_USER_DATA_DIR; $oldC=$env:COOKIES_PATH; $oldE=$env:XHS_LOGIN_STATUS_ENTRY
$p=$null; $form=$null; $view=$null; $stage='Startup'; $bg=[Console]::BackgroundColor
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
    $img=[Drawing.Bitmap]::new($stream)
    try {
        try {
            Add-Type -AssemblyName System.Windows.Forms
            if (-not [Environment]::UserInteractive) { throw 'No interactive desktop' }
            $form=[Windows.Forms.Form]::new()
            $form.Text='Xiaohongshu - test login'
            $form.StartPosition='CenterScreen'
            $form.ClientSize=[Drawing.Size]::new(380,380)
            $form.TopMost=$true
            $form.BackColor=[Drawing.Color]::White
            $picture=[Windows.Forms.PictureBox]::new()
            $picture.Location=[Drawing.Point]::new(30,30)
            $picture.Size=[Drawing.Size]::new(320,320)
            $view=[Drawing.Bitmap]::new(320,320)
            $g=[Drawing.Graphics]::FromImage($view)
            try {
                $g.Clear([Drawing.Color]::White)
                $g.InterpolationMode=[Drawing.Drawing2D.InterpolationMode]::NearestNeighbor
                $g.PixelOffsetMode=[Drawing.Drawing2D.PixelOffsetMode]::Half
                $scale=320.0/[Math]::Max($img.Width,$img.Height)
                $w=[int][Math]::Floor($img.Width*$scale); $h=[int][Math]::Floor($img.Height*$scale)
                $g.DrawImage($img,[Drawing.Rectangle]::new([int]((320-$w)/2),[int]((320-$h)/2),$w,$h))
            } finally { $g.Dispose() }
            $picture.Image=$view
            $form.Controls.Add($picture)
            $form.Show(); $form.Activate()
            [Windows.Forms.Application]::DoEvents()
        } catch {
            if ($form) { $form.Dispose(); $form=$null }
            Write-Host 'No image window; showing the QR in this console.'
            $fg=[Console]::ForegroundColor; $enc=[Console]::OutputEncoding
            try {
                [Console]::OutputEncoding=[Text.Encoding]::UTF8
                $size=[Math]::Min(80,[Console]::WindowWidth-10)
                if ($size -lt 30) { throw 'Console is too narrow to display the QR' }
                $dark=[bool[,]]::new($size+8,$size+8)
                for ($y=0; $y -lt $size; $y++) {
                    for ($x=0; $x -lt $size; $x++) {
                        $px=[int][Math]::Floor(($x+0.5)*$img.Width/$size)
                        $py=[int][Math]::Floor(($y+0.5)*$img.Height/$size)
                        $dark[($x+4),($y+4)]=$img.GetPixel($px,$py).GetBrightness() -lt 0.5
                    }
                }
                for ($y=0; $y -lt ($size+8); $y+=2) {
                    for ($x=0; $x -lt ($size+8); $x++) {
                        [Console]::ForegroundColor=if ($dark[$x,$y]) { 'Black' } else { 'White' }
                        [Console]::BackgroundColor=if ($y+1 -lt ($size+8) -and $dark[$x,($y+1)]) { 'Black' } else { 'White' }
                        [Console]::Write([char]0x2580)
                    }
                    [Console]::WriteLine()
                }
            } finally {
                [Console]::ForegroundColor=$fg
                [Console]::BackgroundColor=$bg
                [Console]::OutputEncoding=$enc
            }
        }
        $stage='Scan'
        Write-Host 'Scan with Xiaohongshu and confirm on your phone. Then click the terminal and press Enter.'
        $until=(Get-Date).AddSeconds(215)
        $confirmed=$false
        while ((Get-Date) -lt $until) {
            if ($form -and -not $form.IsDisposed) { [Windows.Forms.Application]::DoEvents() }
            if ([Console]::KeyAvailable -and [Console]::ReadKey($true).Key -eq 'Enter') { $confirmed=$true; break }
            Start-Sleep -Milliseconds 250
        }
        if (-not $confirmed) { throw 'No manual confirmation before timeout' }
    } finally {
        if ($form) { $form.Dispose() }
        if ($view) { $view.Dispose() }
        $img.Dispose(); $stream.Dispose()
    }
    Clear-Host
    $stage='Login'
    Write-Host 'Checking the new session...'
    $saveUntil=(Get-Date).AddSeconds(12)
    while (-not (Test-Path -LiteralPath $env:COOKIES_PATH) -and (Get-Date) -lt $saveUntil) { Start-Sleep -Milliseconds 500 }
    if (-not (Test-Path -LiteralPath $env:COOKIES_PATH)) { throw 'The test server did not save a signed-in session; search not attempted' }
    Start-Sleep -Seconds 3
    $login=Invoke-RestMethod "$base/api/v1/login/status" -TimeoutSec 50
    if (-not $login.success -or $login.data.is_logged_in -ne $true) { throw 'The test server could not verify sign-in; search not attempted' }
    Write-Host 'Login: verified. Testing search...'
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
    if ($stage -eq 'Search') {
        $frames=Select-String -Path (Join-Path $d '*.log') -Pattern 'xiaohongshu/(?:[a-z_]+\.go):\d+|\b(?:RISK_CONTROL|LOGIN_REQUIRED|REDNOTE_REDIRECT|UPSTREAM_LOGIN_ERROR)\b' -AllMatches -ErrorAction SilentlyContinue
        $frames | ForEach-Object { $_.Matches.Value } | Select-Object -Unique -First 8
    }
    "Test folder: $d"
}
