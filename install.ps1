# Instalador de bita, el CLI de Bitácora, para Windows (PowerShell 5.1+).
#
#   irm https://raw.githubusercontent.com/MothyLag/bitacora-cli/main/install.ps1 | iex
#
# Para pasar opciones, descárgalo y ejecútalo:
#   .\install.ps1 -Version v1.2.0 -Dir C:\tools
#
# Opciones (parámetros o variables de entorno):
#   -Version vX.Y.Z   BITA_VERSION       versión a instalar (por defecto, la última)
#   -Dir <ruta>       BITA_INSTALL_DIR   dónde instalar (por defecto %LOCALAPPDATA%\Programs\bita)
#
# Descarga el .zip de las releases de GitHub, verifica su SHA-256 contra
# checksums.txt, instala bita.exe y añade el directorio al PATH del usuario.
param(
    [string]$Version = $(if ($env:BITA_VERSION) { $env:BITA_VERSION } else { "latest" }),
    [string]$Dir = $(if ($env:BITA_INSTALL_DIR) { $env:BITA_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "Programs\bita" })
)
$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$Repo = "MothyLag/bitacora-cli"
$ReleasesUrl = if ($env:BITA_RELEASES_URL) { $env:BITA_RELEASES_URL } else { "https://github.com/$Repo/releases" }

function Die($msg) { Write-Error "bita install: $msg"; exit 1 }

switch ($env:PROCESSOR_ARCHITECTURE) {
    "AMD64" { $arch = "amd64" }
    "ARM64" { $arch = "arm64" }
    default { Die "arquitectura $env:PROCESSOR_ARCHITECTURE no soportada (amd64 y arm64)" }
}

if ($Version -eq "latest") {
    try { $Version = (Invoke-RestMethod "https://api.github.com/repos/$Repo/releases/latest").tag_name }
    catch { Die "no se pudo consultar la última versión en GitHub (indica una con -Version)" }
    if (-not $Version) { Die "no se encontró ninguna release publicada en $Repo" }
}
$tag = if ($Version.StartsWith("v")) { $Version } else { "v$Version" }
if ($tag -notmatch '^v\d+\.\d+\.\d+$') { Die "versión '$Version' inválida: usa vX.Y.Z" }

$asset = "bita_$($tag.Substring(1))_windows_$arch.zip"
$tmp = Join-Path ([IO.Path]::GetTempPath()) ("bita-" + [Guid]::NewGuid())
New-Item -ItemType Directory $tmp | Out-Null
try {
    Write-Host "Descargando bita $tag (windows/$arch)…"
    try { Invoke-WebRequest "$ReleasesUrl/download/$tag/$asset" -OutFile "$tmp\$asset" }
    catch { Die "no se pudo descargar $asset; ¿existe la release $tag?" }
    try { Invoke-WebRequest "$ReleasesUrl/download/$tag/checksums.txt" -OutFile "$tmp\checksums.txt" }
    catch { Die "no se pudo descargar checksums.txt de la release $tag" }

    $line = Get-Content "$tmp\checksums.txt" | Where-Object { ($_ -split '\s+')[1] -in @($asset, "*$asset") } | Select-Object -First 1
    if (-not $line) { Die "checksums.txt no incluye $asset" }
    $expected = ($line -split '\s+')[0].ToLower()
    $actual = (Get-FileHash "$tmp\$asset" -Algorithm SHA256).Hash.ToLower()
    if ($expected -ne $actual) { Die "la suma SHA-256 de $asset no coincide (esperada $expected, obtenida $actual); no se instaló nada" }

    Expand-Archive "$tmp\$asset" -DestinationPath "$tmp\out" -Force
    if (-not (Test-Path "$tmp\out\bita.exe")) { Die "el archivo $asset está dañado" }

    New-Item -ItemType Directory -Force $Dir | Out-Null
    # Copiar y renombrar: nunca queda un bita.exe a medio escribir.
    Copy-Item "$tmp\out\bita.exe" "$Dir\bita.exe.new" -Force
    Move-Item "$Dir\bita.exe.new" "$Dir\bita.exe" -Force
} finally {
    Remove-Item $tmp -Recurse -Force -ErrorAction SilentlyContinue
}

Write-Host "✔ $(& "$Dir\bita.exe" --version) instalado en $Dir\bita.exe"

$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if (($userPath -split ';') -notcontains $Dir) {
    [Environment]::SetEnvironmentVariable("Path", (($userPath, $Dir | Where-Object { $_ }) -join ';'), "User")
    Write-Host "Añadí $Dir al PATH del usuario; abre una terminal nueva para usar 'bita'."
}
if (-not (Get-Command git -ErrorAction SilentlyContinue)) {
    Write-Warning "bita necesita git instalado y en el PATH."
}
Write-Host ""
Write-Host "Empieza con: bita init   (o bita clone <origen>)"
