param(
    [ValidateSet('amd64', 'arm64')][string]$Architecture = 'amd64',
    [switch]$VerifyWebViewOnly
)
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot -Parent
$windows = Get-Content (Join-Path $PSScriptRoot 'windows-runtimes.json') -Raw | ConvertFrom-Json
$platforms = Get-Content (Join-Path $PSScriptRoot 'platform-runtimes.json') -Raw | ConvertFrom-Json
$view = if ($Architecture -eq 'arm64') { $platforms.webview2_arm64 } else { $windows.webview2 }
if (!$VerifyWebViewOnly -and !$view.sha256) { throw 'WebView2 download has not been SHA-256 pinned after signature verification' }
$runtime = Join-Path $env:RUNNER_TEMP "artex-runtimes-$Architecture"
New-Item -ItemType Directory -Force $runtime | Out-Null
$cab = Join-Path $runtime 'webview2.cab'
Invoke-WebRequest $view.url -OutFile $cab
$hash = (Get-FileHash $cab -Algorithm SHA256).Hash.ToLowerInvariant()
if ($view.sha256 -and $hash -ne $view.sha256) { throw 'WebView2 pinned checksum mismatch' }
function Assert-MicrosoftSignature([string]$Path) {
    $signature = Get-AuthenticodeSignature $Path
    if ($signature.Status -ne 'Valid' -or $signature.SignerCertificate.Subject -notmatch '(^|,\s*)CN=Microsoft Corporation(,|$)') {
        throw "Invalid Microsoft signature: $Path ($($signature.Status))"
    }
    return $signature.SignerCertificate.Thumbprint
}
$cabSigner = Assert-MicrosoftSignature $cab
$viewRoot = Join-Path $runtime 'webview2'
New-Item -ItemType Directory -Force $viewRoot | Out-Null
& expand.exe $cab '-F:*' $viewRoot
if ($LASTEXITCODE -ne 0) { throw 'WebView2 extraction failed' }
$viewArch = if ($Architecture -eq 'arm64') { 'arm64' } else { 'x64' }
$viewDir = Join-Path $viewRoot "Microsoft.WebView2.FixedVersionRuntime.$($view.version).$viewArch"
$exeSigner = Assert-MicrosoftSignature (Join-Path $viewDir 'msedgewebview2.exe')
Copy-Item (Join-Path $root 'licenses/webview2-fixed-license.txt') (Join-Path $viewDir 'LICENSE.txt')
$receipt = @{
    architecture = $Architecture
    url = $view.url
    sha256 = $hash
    cab_signature_valid = $true
    executable_signature_valid = $true
    cab_signer_thumbprint = $cabSigner
    executable_signer_thumbprint = $exeSigner
}
$receipt | ConvertTo-Json | Set-Content (Join-Path $runtime 'runtime-verification.json') -Encoding utf8
$receipt | ConvertTo-Json | Write-Output
if ($VerifyWebViewOnly) { return }
$pgZip = Join-Path $runtime 'postgresql.zip'
Invoke-WebRequest $windows.postgresql.url -OutFile $pgZip
if ((Get-FileHash $pgZip -Algorithm SHA256).Hash -ne $windows.postgresql.sha256) { throw 'PostgreSQL official checksum mismatch' }
Expand-Archive $pgZip -DestinationPath $runtime
$pg = Join-Path $runtime 'pgsql'
# PostgreSQL 16's official Windows distribution is x64. Windows 11 ARM64 runs
# that unchanged distribution through its built-in x64 compatibility layer.
"ARTEX_TEST_PG_BIN=$pg/bin" >> $env:GITHUB_ENV
"ARTEX_POSTGRES_DIR=$pg" >> $env:GITHUB_ENV
"ARTEX_WEBVIEW_DIR=$viewDir" >> $env:GITHUB_ENV
