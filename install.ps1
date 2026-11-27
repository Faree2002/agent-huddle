# Instalador de Agent Huddle para Windows.
#
# Con el repositorio público, en PowerShell:
#   irm https://raw.githubusercontent.com/Faree2002/agent-huddle/main/install.ps1 | iex
# Con un zip ya descargado de Releases:
#   .\install.ps1 -Zip .\AgentHuddle-0.4.0-windows-amd64.zip
#
# Baja la última versión, verifica su SHA-256 y ejecuta "huddle.exe setup", que pregunta antes
# de cambiar la configuración de Claude Code. No necesita Go, Git ni permisos de administrador.
param(
  [string]$Zip,
  [string]$Version = "latest",
  [string]$Repo = "Faree2002/agent-huddle",
  # Install even if the release has no SHA256SUMS.txt (not recommended).
  [switch]$SkipVerify
)
$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$work = Join-Path ([IO.Path]::GetTempPath()) ("AgentHuddle-" + [Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Path $work | Out-Null
try {
  if (-not $Zip) {
    $api = if ($Version -eq "latest") { "https://api.github.com/repos/$Repo/releases/latest" }
           else { "https://api.github.com/repos/$Repo/releases/tags/v$($Version.TrimStart('v'))" }
    Write-Host "Buscando la versión en GitHub..."
    try { $rel = Invoke-RestMethod -Uri $api -Headers @{ "User-Agent" = "agent-huddle-installer" } }
    catch { throw "No se pudo consultar GitHub Releases ($api). Si el repositorio es privado, descargá el zip desde la página de Releases y usá: .\install.ps1 -Zip <archivo.zip>" }
    $asset = $rel.assets | Where-Object { $_.name -like "*windows-amd64.zip" } | Select-Object -First 1
    if (-not $asset) { throw "La release $($rel.tag_name) no tiene el paquete de Windows." }
    $Zip = Join-Path $work $asset.name
    Write-Host "Descargando $($asset.name)..."
    Invoke-WebRequest -Uri $asset.browser_download_url -OutFile $Zip -UseBasicParsing
    $sums = $rel.assets | Where-Object { $_.name -eq "SHA256SUMS.txt" } | Select-Object -First 1
    if ($sums) {
      $sumsFile = Join-Path $work "SHA256SUMS.txt"
      Invoke-WebRequest -Uri $sums.browser_download_url -OutFile $sumsFile -UseBasicParsing
      $line = Get-Content $sumsFile | Where-Object { $_ -match [Regex]::Escape($asset.name) } | Select-Object -First 1
      if (-not $line) { throw "SHA256SUMS.txt no menciona $($asset.name)." }
      $expected = ($line -split "\s+")[0].ToLower()
      $actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $Zip).Hash.ToLower()
      if ($expected -ne $actual) { throw "El SHA-256 del zip no coincide: descarga dañada o alterada. No se instaló nada." }
      Write-Host "Verificación SHA-256: OK"
    } elseif ($SkipVerify) {
      Write-Warning "La release no trae SHA256SUMS.txt: se instala SIN verificar porque usaste -SkipVerify."
    } else {
      throw "La release no trae SHA256SUMS.txt: no se puede verificar la descarga, así que no se instaló nada. Si igual querés instalarla, usá -SkipVerify."
    }
  }
  $Zip = (Resolve-Path -LiteralPath $Zip).Path
  $dest = Join-Path $work "pkg"
  Expand-Archive -LiteralPath $Zip -DestinationPath $dest -Force
  $exe = Get-ChildItem -Path $dest -Recurse -Filter "huddle.exe" | Select-Object -First 1
  if (-not $exe) { throw "El zip no contiene huddle.exe." }
  Get-ChildItem -Path $exe.DirectoryName -Filter "*.exe" | Unblock-File
  & $exe.FullName setup
  if ($LASTEXITCODE -ne 0) { throw "huddle setup terminó con error ($LASTEXITCODE)." }
}
finally {
  Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
}
