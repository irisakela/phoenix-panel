<#
.SYNOPSIS
    Phoenix panel installer for Windows.

.DESCRIPTION
    Run in an elevated PowerShell (Run as Administrator):

        irm https://raw.githubusercontent.com/sylphiras/phoenix-panel/main/install.ps1 -OutFile install.ps1
        powershell -ExecutionPolicy Bypass -File .\install.ps1

    Every question has a parameter, for example:

        powershell -ExecutionPolicy Bypass -File .\install.ps1 -Domain panel.example.com -Https LetsEncrypt

    Fresh install: installs MariaDB (unless you use your own database), creates
    the database, the configuration, an administrator, a Windows service and
    either serves HTTPS itself (Let's Encrypt or your own certificate) or sits
    behind your own reverse proxy (IIS, Caddy, nginx).

    Existing Pterodactyl panel: pass -Mode Pterodactyl -PterodactylEnv with a
    copy of its .env. Phoenix reuses its database; nothing in it is deleted.

    When run interactively it asks what to do: install (or update), uninstall,
    repair or install the public demo. -Install, -Uninstall, -Repair and -Demo
    skip that question; with -Yes or redirected input it installs.

    -Demo installs (or updates) Phoenix as the public demo: a read-only demo
    account (-DemoUsername, -DemoPassword) is shown on the login page. It only
    works on the official Phoenix demo server.

    Wings itself still needs Linux with Docker: only the panel runs on Windows.
    Option 4 (or -Wings) explains how to connect a Linux server's Wings to
    this panel; install.sh on a Linux server installs both and connects them.

.PARAMETER Https
    None         plain http on -Port (default when the domain is an IP address)
    LetsEncrypt  Phoenix gets and renews a Let's Encrypt certificate itself
                 (ports 80 and 443; the domain must point at this machine)
    Certificate  use -CertFile and -KeyFile (PEM), reloaded when they change
    Proxy        listen on 127.0.0.1:-Port behind your own reverse proxy
#>
[CmdletBinding()]
param(
    [string]$Version = "latest",
    [string]$BinaryPath = "",
    [ValidateSet("", "Fresh", "Pterodactyl")][string]$Mode = "",
    [string]$PterodactylEnv = "",
    [string]$Domain = "",
    [int]$Port = 8080,
    [string]$Timezone = "",
    [ValidateSet("", "None", "LetsEncrypt", "Certificate", "Proxy")][string]$Https = "",
    [string]$LetsEncryptEmail = "",
    [string]$CertFile = "",
    [string]$KeyFile = "",
    [string]$ProxyUrl = "",
    [switch]$InstallDatabase,
    [switch]$NoInstallDatabase,
    [string]$MariaDbVersion = "11.4",
    [string]$DbHost = "127.0.0.1",
    [int]$DbPort = 3306,
    [string]$DbName = "phoenix",
    [string]$DbUser = "phoenix",
    [string]$DbPassword = "",
    [string]$DbAdminUser = "",
    [string]$DbAdminPassword = "",
    [string]$AdminEmail = "",
    [string]$AdminUsername = "",
    [string]$AdminPassword = "",
    [string]$InstallDir = (Join-Path $env:ProgramFiles "Phoenix"),
    [string]$DataDir = (Join-Path $env:ProgramData "Phoenix"),
    [switch]$NoFirewall,
    [switch]$Yes,
    [switch]$Install,
    [switch]$Uninstall,
    [switch]$Repair,
    [switch]$Wings,
    [switch]$Demo,
    [string]$DemoUsername = "demo",
    [string]$DemoPassword = "Demo1234"
)

$ErrorActionPreference = "Stop"
$ProgressPreference = "SilentlyContinue"   # Invoke-WebRequest is very slow with the progress bar
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

$Repo = "sylphiras/phoenix-panel"
$ServiceName = "Phoenix"
$Exe = Join-Path $InstallDir "phoenix.exe"
$EnvFile = Join-Path $DataDir ".env"
$LogDir = Join-Path $DataDir "logs"
$CertDir = Join-Path $DataDir "certs"
$RunAs = "NT AUTHORITY\LocalService"

# ---- Output helpers ----

function Info($m) { Write-Host "==> " -ForegroundColor DarkYellow -NoNewline; Write-Host $m }
function Ok($m) { Write-Host "OK  " -ForegroundColor Green -NoNewline; Write-Host $m }
function Warn($m) { Write-Host "!   " -ForegroundColor DarkYellow -NoNewline; Write-Host $m }
function Die($m) { Write-Host "error: " -ForegroundColor Red -NoNewline; Write-Host $m; exit 1 }

$Interactive = -not $Yes -and [Environment]::UserInteractive -and -not [Console]::IsInputRedirected

function Ask([string]$Question, [string]$Current, [string]$Default) {
    if ($Current) { return $Current }
    if (-not $Interactive) {
        if ($Default) { return $Default }
        Die "${Question}: no value given (pass the matching parameter, see Get-Help .\install.ps1 -Full)"
    }
    while ($true) {
        $prompt = if ($Default) { "$Question [$Default]" } else { $Question }
        $r = Read-Host $prompt
        if (-not $r) { $r = $Default }
        if ($r) { return $r.Trim() }
    }
}

function AskSecret([string]$Question, [string]$Current) {
    if ($Current -or -not $Interactive) { return $Current }
    $s = Read-Host $Question -AsSecureString
    $b = [Runtime.InteropServices.Marshal]::SecureStringToBSTR($s)
    try { return [Runtime.InteropServices.Marshal]::PtrToStringBSTR($b) } finally { [Runtime.InteropServices.Marshal]::ZeroFreeBSTR($b) }
}

function AskYesNo([string]$Question, [bool]$Default) {
    if (-not $Interactive) { return $Default }
    $d = if ($Default) { "yes" } else { "no" }
    $r = Ask "$Question (yes/no)" "" $d
    return $r -match '^(y|yes)$'
}

function AskChoice([string]$Question, [string]$Current, [string[]]$Options, [string]$Default) {
    if ($Current) { return $Current }
    if (-not $Interactive) { return $Default }
    Write-Host $Question
    for ($i = 0; $i -lt $Options.Count; $i++) { Write-Host ("  {0}) {1}" -f ($i + 1), $Options[$i]) }
    $def = [array]::IndexOf(($Options | ForEach-Object { ($_ -split ' ')[0] }), $Default) + 1
    while ($true) {
        $r = Ask "Choose 1-$($Options.Count)" "" "$def"
        $n = 0
        if ([int]::TryParse($r, [ref]$n) -and $n -ge 1 -and $n -le $Options.Count) { return ($Options[$n - 1] -split ' ')[0] }
    }
}

function RandomPassword([int]$Length = 32) {
    $chars = [char[]]"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
    $bytes = New-Object byte[] $Length
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    $rng.GetBytes($bytes)
    -join ($bytes | ForEach-Object { $chars[$_ % $chars.Length] })
}

# Runs phoenix.exe with the panel's .env and stops the script when it fails.
function Phx {
    & $Exe -env $EnvFile @args
    if ($LASTEXITCODE -ne 0) { Die "phoenix $($args[0]) failed (exit code $LASTEXITCODE)" }
}

function ServiceExists { [bool](Get-Service -Name $ServiceName -ErrorAction SilentlyContinue) }

# ---- Checks ----

$principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    Die "run this script in an elevated PowerShell (right-click PowerShell, Run as Administrator)"
}
$Arch = switch ($env:PROCESSOR_ARCHITECTURE) {
    "AMD64" { "amd64" }
    "ARM64" { "arm64" }
    default { Die "unsupported CPU architecture $($env:PROCESSOR_ARCHITECTURE) (amd64 and arm64 are supported)" }
}

Write-Host ""
Write-Host "  Phoenix" -ForegroundColor DarkYellow -NoNewline
Write-Host " - a modern panel for Pterodactyl Wings (Windows installer)"
Write-Host ""

# ---- What to do ----

$Action = if ($Demo) { "Install" } elseif ($Wings) { "Wings" } elseif ($Uninstall) { "Uninstall" } elseif ($Repair) { "Repair" } elseif ($Install) { "Install" } else { "" }
if (-not $Action) {
    if ($Interactive) {
        $installed = (Test-Path $Exe) -and (Test-Path $EnvFile)
        if ($installed) { Write-Host "  1) Update      download the latest release and restart" }
        else { Write-Host "  1) Install" }
        Write-Host "  2) Uninstall   remove the service, program files and firewall rules; keeps the database"
        Write-Host "  3) Repair      reinstall the program and service, fix permissions, restart"
        Write-Host "  4) Wings       how to connect Wings (it needs Linux with Docker, not Windows)"
        Write-Host "  5) Public demo install a read-only demo for the public; official demo server only"
        Write-Host ""
        while (-not $Action) {
            $r = Ask "Choose an option" "" "1"
            switch -Regex ($r.ToLower()) {
                '^(1|install|update)$' { $Action = "Install" }
                '^(2|uninstall)$' { $Action = "Uninstall" }
                '^(3|repair)$' { $Action = "Repair" }
                '^(4|wings)$' { $Action = "Wings" }
                '^(5|demo)$' { $Action = "Install"; $Demo = $true }
                default { Warn "enter a number from 1 to 5" }
            }
        }
        Write-Host ""
    } else {
        $Action = "Install"
    }
}

# ---- Wings ----

if ($Action -eq "Wings") {
    Write-Host "Wings, the daemon that runs game servers, needs Linux with Docker, so it"
    Write-Host "cannot be installed on Windows (and Docker Desktop or WSL2 is not supported"
    Write-Host "by Wings). Phoenix on this machine can manage Wings on a Linux server:"
    Write-Host ""
    Write-Host "  1. In the panel, open Admin > Locations and create a location, then"
    Write-Host "     Admin > Nodes > Create New. Use the Linux server's domain as the FQDN."
    Write-Host "  2. On the Linux server, install Docker and Wings as in"
    Write-Host "     https://pterodactyl.io/wings/1.0/installing.html"
    Write-Host "  3. Copy the node's configuration to /etc/pterodactyl/config.yml there, from"
    Write-Host "     the node's Configuration tab or with:"
    Write-Host "       & `"$Exe`" -env `"$EnvFile`" node:configuration --format yaml <node id>"
    Write-Host "  4. Run 'systemctl enable --now wings' on the Linux server."
    Write-Host ""
    Write-Host "To run the panel and Wings on one machine, use a Linux server and install.sh,"
    Write-Host "which sets up both and connects them."
    exit 0
}

# ---- Uninstall ----

if ($Action -eq "Uninstall") {
    if ($Interactive -and -not (AskYesNo "Remove Phoenix from this computer" $false)) { Die "cancelled; nothing was changed" }
    Info "Removing Phoenix"
    if ((Test-Path $Exe) -and (ServiceExists)) { & $Exe service:uninstall | Out-Null }
    elseif (ServiceExists) { sc.exe delete $ServiceName | Out-Null }
    Get-NetFirewallRule -Group "Phoenix panel" -ErrorAction SilentlyContinue | Remove-NetFirewallRule
    Remove-Item -Recurse -Force $InstallDir -ErrorAction SilentlyContinue
    if ((Test-Path $DataDir) -and $Interactive -and (AskYesNo "Also delete $DataDir (configuration, logs and certificates)" $false)) {
        Remove-Item -Recurse -Force $DataDir
        Ok "Deleted $DataDir"
    }
    Ok "Phoenix removed. The database was kept; drop it yourself if you no longer need it."
    exit 0
}

# ---- Get the binary ----

function Install-Binary {
    if ($script:BinaryDone) { return }
    New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
    $tmp = Join-Path ([IO.Path]::GetTempPath()) ("phoenix-" + [guid]::NewGuid())
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        $new = Join-Path $tmp "phoenix.exe"
        if ($BinaryPath) {
            Copy-Item $BinaryPath $new
        } else {
            $base = "https://github.com/$Repo/releases/latest/download"
            if ($Version -ne "latest") { $base = "https://github.com/$Repo/releases/download/$Version" }
            $file = "phoenix-windows-$Arch.exe"
            Info "Downloading Phoenix ($Version, windows-$Arch)"
            try { Invoke-WebRequest -UseBasicParsing "$base/$file" -OutFile $new }
            catch { Die "download failed ($($_.Exception.Message)). If no release exists yet, build phoenix.exe yourself and pass -BinaryPath" }
            try {
                $sums = (Invoke-WebRequest -UseBasicParsing "$base/checksums.txt").Content
                if ($sums -is [byte[]]) { $sums = [Text.Encoding]::UTF8.GetString($sums) }
                $line = $sums -split "`n" | Where-Object { ($_ -split '\s+')[1] -eq $file } | Select-Object -First 1
                if ($line) {
                    $want = ($line -split '\s+')[0]
                    $got = (Get-FileHash $new -Algorithm SHA256).Hash
                    if ($want -ne $got.ToLower()) { Die "checksum mismatch for the downloaded binary" }
                }
            } catch [System.Net.WebException] { Warn "no checksums.txt in the release; skipping the checksum check" }
        }
        # The running service holds the file open.
        if (ServiceExists) { Stop-Service $ServiceName -Force -ErrorAction SilentlyContinue }
        Copy-Item $new $Exe -Force
    } finally {
        Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
    }
    Ok ("Installed " + (& $Exe version))
    $script:BinaryDone = $true
}

# The service account (LocalService) may read the configuration and write
# logs and certificates; other users cannot read the .env (it holds secrets).
function Set-DataDirPermissions {
    foreach ($d in @($DataDir, $LogDir, $CertDir)) { New-Item -ItemType Directory -Force -Path $d | Out-Null }
    # S-1-5-32-544 Administrators, S-1-5-18 SYSTEM, S-1-5-19 LocalService
    icacls $DataDir /inheritance:r /grant:r "*S-1-5-32-544:(OI)(CI)F" "*S-1-5-18:(OI)(CI)F" "*S-1-5-19:(OI)(CI)RX" | Out-Null
    foreach ($d in @($LogDir, $CertDir)) { icacls $d /grant "*S-1-5-19:(OI)(CI)M" | Out-Null }
    if ($LASTEXITCODE -ne 0) { Die "could not set permissions on $DataDir" }
}

function Install-Service {
    $depends = @()
    if (Get-Service -Name "MariaDB" -ErrorAction SilentlyContinue) { $depends += "MariaDB" }
    $svcArgs = @("-env", $EnvFile, "service:install", "-account", $RunAs, "-log", (Join-Path $LogDir "phoenix.log"), "-start=false")
    # Windows PowerShell drops empty arguments, so only pass -depends when set.
    if ($depends.Count -gt 0) { $svcArgs += @("-depends", ($depends -join ",")) }
    & $Exe @svcArgs
    if ($LASTEXITCODE -ne 0) { Die "could not install the Windows service" }
    & $Exe service:start
    if ($LASTEXITCODE -ne 0) { Die "the service did not start; see $LogDir\phoenix.log and the Windows Event Log" }
}

# Test-PanelHealthy waits up to ten seconds for Phoenix to answer on the
# port in its .env. Panels that serve https themselves are not checked.
function Test-PanelHealthy {
    $listen = (Select-String -Path $EnvFile -Pattern '^PHOENIX_LISTEN=(.*)$' | Select-Object -Last 1)
    $p = if ($listen) { ($listen.Matches[0].Groups[1].Value.Trim('"') -split ':')[-1] } else { "8080" }
    if (Select-String -Path $EnvFile -Pattern '^PHOENIX_TLS_(ACME=true|CERT=.+)' -Quiet) { return $true }
    for ($i = 0; $i -lt 20; $i++) {
        try { Invoke-WebRequest -UseBasicParsing "http://127.0.0.1:$p/api/phoenix/health" -TimeoutSec 2 | Out-Null; return $true } catch { Start-Sleep -Milliseconds 500 }
    }
    return $false
}

# ---- Public demo ----

# Creates the read-only demo account, switches demo mode on and restarts
# Phoenix. demo:enable checks again that this is the demo server.
function Setup-Demo {
    Info "Setting up the public demo"
    Phx demo:enable -username $DemoUsername -password $DemoPassword
    Set-DataDirPermissions
    Restart-Service $ServiceName
    Ok "Public demo is on: the login page shows the account $DemoUsername"
}

# Check before changing anything that this machine may run the demo. The
# check needs phoenix.exe, so install it first and take it away again if it
# was not here before.
$HadExe = Test-Path $Exe
if ($Demo) {
    Install-Binary
    if (-not ((& $Exe help 2>&1 | Out-String) -match 'demo:check')) { Die "this Phoenix release has no public demo mode; run the installer with a newer -Version" }
    Info "Checking this is the official demo server"
    & $Exe demo:check
    if ($LASTEXITCODE -ne 0) {
        if (-not $HadExe) { Remove-Item -Force $Exe -ErrorAction SilentlyContinue }
        Die "the public demo can only be installed on the official Phoenix demo server. Choose Install for a normal panel."
    }
}

# A configuration left by an uninstall (which keeps $DataDir by default)
# holds the APP_KEY the database was encrypted with: reinstall on top of it.
if ($Action -eq "Install" -and -not $Mode -and -not $HadExe -and (Test-Path $EnvFile) -and
    (Select-String -Path $EnvFile -Pattern '^APP_KEY=.+' -Quiet)) {
    Info "Found the configuration of an earlier install in ${DataDir}: reinstalling with it"
    $Action = "Repair"
}

# ---- Repair ----

if ($Action -eq "Repair") {
    if (-not (Test-Path $EnvFile)) { Die "Phoenix is not installed here ($EnvFile is missing); choose Install instead" }
    Info "Repairing Phoenix"
    Install-Binary
    Set-DataDirPermissions
    Ok "Fixed permissions on $DataDir"
    Info "Running database migrations"
    Phx migrate
    Install-Service
    & $Exe service:status
    Ok "Phoenix is repaired and running"
    if ($Demo) { Setup-Demo }
    exit 0
}

# ---- Update an existing install ----

if ($HadExe -and (Test-Path $EnvFile) -and -not $Mode) {
    Info "Phoenix is already installed: updating it"
    # Keep the running version so a bad update can be undone.
    $previous = "$Exe.previous"
    Copy-Item $Exe $previous -Force
    Install-Binary
    Set-DataDirPermissions
    & $Exe -env $EnvFile migrate
    $failed = if ($LASTEXITCODE -ne 0) { "the database migrations failed" } else { $null }
    if (-not $failed) {
        Install-Service
        if (-not (Test-PanelHealthy)) { $failed = "Phoenix did not answer after the update" }
    }
    if ($failed) {
        Warn "${failed}: going back to the previous version"
        Stop-Service $ServiceName -Force -ErrorAction SilentlyContinue
        Copy-Item $previous $Exe -Force
        Start-Service $ServiceName -ErrorAction SilentlyContinue
        if (Test-PanelHealthy) { Die "the update was undone and the previous version is running again; see $LogDir\phoenix.log" }
        Die "the update failed and the previous version did not start; see $LogDir\phoenix.log"
    }
    Ok "Phoenix updated and restarted"
    if ($Demo) { Setup-Demo }
    exit 0
}

# ---- Questions ----

if (-not $Mode) {
    if ($PterodactylEnv) { $Mode = "Pterodactyl" } else { $Mode = "Fresh" }
}
if ($Mode -eq "Pterodactyl") {
    $PterodactylEnv = Ask "Path to a copy of your Pterodactyl .env" $PterodactylEnv ""
    if (-not (Test-Path $PterodactylEnv)) { Die "$PterodactylEnv does not exist" }
}

function Env-Value([string]$Key, [string]$File) {
    $line = Get-Content $File | Where-Object { $_ -match "^$Key=" } | Select-Object -Last 1
    if ($line) { return ($line -replace "^$Key=", "").Trim('"') }
    return ""
}

# Windows timezone names to IANA names (APP_TIMEZONE).
function Default-Timezone {
    $id = (Get-TimeZone).Id
    $iana = $null
    try { if ([TimeZoneInfo]::TryConvertWindowsIdToIanaId($id, [ref]$iana)) { return $iana } } catch { }
    $map = @{
        "UTC" = "UTC"; "GMT Standard Time" = "Europe/London"; "W. Europe Standard Time" = "Europe/Berlin"
        "Romance Standard Time" = "Europe/Paris"; "Central Europe Standard Time" = "Europe/Budapest"
        "Central European Standard Time" = "Europe/Warsaw"; "E. Europe Standard Time" = "Europe/Chisinau"
        "FLE Standard Time" = "Europe/Kiev"; "Russian Standard Time" = "Europe/Moscow"; "Turkey Standard Time" = "Europe/Istanbul"
        "Eastern Standard Time" = "America/New_York"; "Central Standard Time" = "America/Chicago"
        "Mountain Standard Time" = "America/Denver"; "US Mountain Standard Time" = "America/Phoenix"
        "Pacific Standard Time" = "America/Los_Angeles"; "Alaskan Standard Time" = "America/Anchorage"
        "Hawaiian Standard Time" = "Pacific/Honolulu"; "Atlantic Standard Time" = "America/Halifax"
        "E. South America Standard Time" = "America/Sao_Paulo"; "India Standard Time" = "Asia/Kolkata"
        "China Standard Time" = "Asia/Shanghai"; "Tokyo Standard Time" = "Asia/Tokyo"; "Korea Standard Time" = "Asia/Seoul"
        "Singapore Standard Time" = "Asia/Singapore"; "AUS Eastern Standard Time" = "Australia/Sydney"
        "New Zealand Standard Time" = "Pacific/Auckland"; "South Africa Standard Time" = "Africa/Johannesburg"
    }
    if ($map.ContainsKey($id)) { return $map[$id] }
    return "UTC"
}

$defaultTz = Default-Timezone
$defaultDomain = $env:COMPUTERNAME
try { $defaultDomain = ([Net.Dns]::GetHostEntry([Net.Dns]::GetHostName())).HostName } catch { }
if ($Mode -eq "Pterodactyl") {
    $oldTz = Env-Value "APP_TIMEZONE" $PterodactylEnv
    if ($oldTz) { $defaultTz = $oldTz }
    $oldUrl = Env-Value "APP_URL" $PterodactylEnv
    if ($oldUrl) { try { $defaultDomain = ([Uri]$oldUrl).Host } catch { } }
}
$Timezone = Ask "Timezone" $Timezone $defaultTz
$Domain = Ask "Domain or IP address of the panel" $Domain $defaultDomain
$isIp = [bool]($Domain -as [Net.IPAddress])

$Https = AskChoice "How should the panel be reached?" $Https @(
    "LetsEncrypt  HTTPS on ports 80/443 with a free Let's Encrypt certificate (the domain must point here)",
    "Certificate  HTTPS on ports 80/443 with a certificate file you already have (PEM)",
    "Proxy        behind your own reverse proxy (IIS, Caddy, nginx) on 127.0.0.1",
    "None         plain http on port $Port"
) $(if ($isIp) { "None" } else { "LetsEncrypt" })

$envSettings = @{}
switch ($Https) {
    "LetsEncrypt" {
        if ($isIp) { Die "Let's Encrypt needs a domain name, not an IP address" }
        $LetsEncryptEmail = Ask "E-mail address for Let's Encrypt" $LetsEncryptEmail $AdminEmail
        $Url = "https://$Domain"; $Listen = ":443"
        $envSettings = @{ PHOENIX_TLS_ACME = "true"; PHOENIX_ACME_EMAIL = $LetsEncryptEmail; PHOENIX_ACME_CACHE = $CertDir; PHOENIX_HTTP_LISTEN = ":80" }
        $openPorts = @(80, 443)
    }
    "Certificate" {
        $CertFile = Ask "Certificate file (PEM, with the chain)" $CertFile ""
        $KeyFile = Ask "Private key file (PEM)" $KeyFile ""
        foreach ($f in @($CertFile, $KeyFile)) { if (-not (Test-Path $f)) { Die "$f does not exist" } }
        $CertFile = (Resolve-Path $CertFile).Path; $KeyFile = (Resolve-Path $KeyFile).Path
        # The service account must be able to read them; renewed files are
        # picked up without a restart.
        foreach ($f in @($CertFile, $KeyFile)) { icacls $f /grant "*S-1-5-19:R" | Out-Null }
        $Url = "https://$Domain"; $Listen = ":443"
        $envSettings = @{ PHOENIX_TLS_CERT = $CertFile; PHOENIX_TLS_KEY = $KeyFile; PHOENIX_HTTP_LISTEN = ":80" }
        $openPorts = @(80, 443)
    }
    "Proxy" {
        $Url = Ask "Public URL of the panel (as your proxy serves it)" $ProxyUrl "https://$Domain"
        $Listen = "127.0.0.1:$Port"
        $openPorts = @()
    }
    default {
        $Url = "http://${Domain}:$Port"; $Listen = ":$Port"
        $openPorts = @($Port)
    }
}

if ($openPorts -contains 443 -or $openPorts -contains 80) {
    $busy = Get-NetTCPConnection -State Listen -ErrorAction SilentlyContinue | Where-Object { $openPorts -contains $_.LocalPort } | Select-Object -First 1
    if ($busy -and -not (ServiceExists)) {
        $owner = (Get-Process -Id $busy.OwningProcess -ErrorAction SilentlyContinue).ProcessName
        Warn "port $($busy.LocalPort) is already in use (by $owner; IIS or another web server?). Stop it, or rerun with -Https Proxy."
        if (-not (AskYesNo "Continue anyway" $false)) { exit 1 }
    }
}

if ($Mode -eq "Fresh") {
    if (-not $InstallDatabase -and -not $NoInstallDatabase) {
        $haveDb = [bool](Get-Service -Name "MariaDB", "MySQL*" -ErrorAction SilentlyContinue)
        $InstallDatabase = AskYesNo "Install MariaDB $MariaDbVersion on this machine" (-not $haveDb)
    }
    $AdminEmail = Ask "Administrator e-mail" $AdminEmail ""
    $AdminUsername = Ask "Administrator username" $AdminUsername "admin"
    $AdminPassword = AskSecret "Administrator password (8+ characters, upper and lower case, a number; empty to generate one)" $AdminPassword
}

# ---- Binary and folders ----

Install-Binary
Set-DataDirPermissions

# ---- MariaDB ----

function Install-MariaDB {
    if (Get-Service -Name "MariaDB" -ErrorAction SilentlyContinue) {
        Info "MariaDB is already installed"
        return $null
    }
    Info "Downloading MariaDB $MariaDbVersion"
    # MariaDB ships x64 installers only; Windows on ARM runs them emulated.
    $msiArch = "winx64"
    try {
        $latest = Invoke-RestMethod "https://downloads.mariadb.org/rest-api/mariadb/$MariaDbVersion/latest/"
    } catch { Die "could not reach downloads.mariadb.org ($($_.Exception.Message)). Install MariaDB yourself and rerun with -NoInstallDatabase -DbAdminPassword <root password>" }
    $file = $null; $release = $null
    foreach ($p in $latest.releases.PSObject.Properties) {
        $file = $p.Value.files | Where-Object { $_.file_name -like "*-$msiArch.msi" } | Select-Object -First 1
        if ($file) { $release = $p.Name; break }
    }
    if (-not $file) { Die "no MariaDB $MariaDbVersion installer for windows-$Arch; install MariaDB yourself and rerun with -NoInstallDatabase" }
    $url = $file.file_download_url
    if (-not $url) { $url = "https://downloads.mariadb.org/rest-api/mariadb/$release/$($file.file_name)" }
    $msi = Join-Path ([IO.Path]::GetTempPath()) $file.file_name
    Invoke-WebRequest -UseBasicParsing $url -OutFile $msi
    $want = $file.checksum.sha256sum
    if ($want -and ((Get-FileHash $msi -Algorithm SHA256).Hash.ToLower() -ne $want.ToLower())) { Die "checksum mismatch for $($file.file_name)" }

    Info "Installing MariaDB $release (this takes a minute)"
    $root = RandomPassword 32
    $msiArgs = @("/i", "`"$msi`"", "/qn", "/norestart", "SERVICENAME=MariaDB", "PORT=$DbPort", "PASSWORD=$root", "UTF8=1")
    $p = Start-Process msiexec.exe -ArgumentList $msiArgs -Wait -PassThru
    Remove-Item $msi -ErrorAction SilentlyContinue
    if ($p.ExitCode -ne 0 -and $p.ExitCode -ne 3010) { Die "the MariaDB installer failed (exit code $($p.ExitCode))" }
    Start-Service MariaDB -ErrorAction SilentlyContinue
    # Keep the root password where only administrators can read it.
    $rootFile = Join-Path $DataDir "mariadb-root-password.txt"
    Set-Content -Path $rootFile -Value $root -NoNewline
    icacls $rootFile /inheritance:r /grant:r "*S-1-5-32-544:F" "*S-1-5-18:F" | Out-Null
    Ok "Installed MariaDB (root password saved to $rootFile)"
    return $root
}

# ---- Configuration ----

if ($Mode -eq "Pterodactyl") {
    Info "Copying $PterodactylEnv to $EnvFile"
    Copy-Item $PterodactylEnv $EnvFile -Force
    if (-not (Env-Value "APP_KEY" $EnvFile)) { Die "$PterodactylEnv has no APP_KEY" }
    Warn "Phoenix will connect to $(Env-Value 'DB_HOST' $EnvFile). Make sure that database accepts connections from this machine."
} else {
    if (-not (Test-Path $EnvFile)) { New-Item -ItemType File -Path $EnvFile | Out-Null }
    if (-not $DbPassword) { $DbPassword = RandomPassword 32 }
    $adminPass = $null
    if ($InstallDatabase) {
        $adminPass = Install-MariaDB
        if ($null -eq $adminPass) {
            $DbAdminPassword = AskSecret "MariaDB root password (to create the panel's database)" $DbAdminPassword
            $adminPass = $DbAdminPassword
        }
        $DbHost = "127.0.0.1"
        $userHost = "127.0.0.1"
    } else {
        $DbHost = Ask "Database host" $(if ($DbHost -ne "127.0.0.1") { $DbHost } else { "" }) "127.0.0.1"
        $DbPort = [int](Ask "Database port" "" "$DbPort")
        $DbName = Ask "Database name" "" $DbName
        $DbUser = Ask "Database user" "" $DbUser
        $userHost = if ($DbHost -in @("127.0.0.1", "localhost")) { "127.0.0.1" } else { "%" }
        $create = $DbAdminPassword -or (AskYesNo "Create the database and user now? (needs an admin account such as root; say no if they exist)" $false)
        if ($create) {
            if (-not $DbAdminUser) { $DbAdminUser = Ask "Database admin user" "" "root" }
            $DbAdminPassword = AskSecret "Password of $DbAdminUser" $DbAdminPassword
            $adminPass = $DbAdminPassword
        } else {
            $DbPassword = AskSecret "Password of $DbUser" $(if ($PSBoundParameters.ContainsKey("DbPassword")) { $DbPassword } else { "" })
        }
    }
    if ($null -ne $adminPass) {
        if (-not $DbAdminUser) { $DbAdminUser = "root" }
        $env:PHOENIX_DB_ADMIN_PASSWORD = $adminPass
        $env:PHOENIX_DB_PASSWORD = $DbPassword
        try {
            # MariaDB can take a few seconds to accept connections after it starts.
            for ($i = 0; $i -lt 10; $i++) {
                & $Exe database:create -host $DbHost -port $DbPort -admin-user $DbAdminUser -database $DbName -username $DbUser -user-host $userHost
                if ($LASTEXITCODE -eq 0) { break }
                Start-Sleep -Seconds 3
            }
            if ($LASTEXITCODE -ne 0) { Die "could not create the database" }
        } finally { Remove-Item Env:\PHOENIX_DB_ADMIN_PASSWORD -ErrorAction SilentlyContinue }
    }
    $env:PHOENIX_DB_PASSWORD = $DbPassword
    try {
        Phx key:generate
        Phx environment:database --no-interaction --host $DbHost --port $DbPort --database $DbName --username $DbUser
    } finally { Remove-Item Env:\PHOENIX_DB_PASSWORD -ErrorAction SilentlyContinue }
}

$author = @()
if ($AdminEmail) { $author = @("--author", $AdminEmail) }
Phx environment:setup --no-interaction --url $Url --timezone $Timezone --listen $Listen @author

# Built-in HTTPS settings; cleared when another mode was picked.
$envLines = [IO.File]::ReadAllLines($EnvFile) | Where-Object { $_ -notmatch '^(PHOENIX_TLS_ACME|PHOENIX_ACME_EMAIL|PHOENIX_ACME_CACHE|PHOENIX_HTTP_LISTEN|PHOENIX_TLS_CERT|PHOENIX_TLS_KEY)=' }
foreach ($k in $envSettings.Keys) {
    $v = $envSettings[$k]
    if ($v -match '[\s#"''$\\=]') { $v = '"' + ($v -replace '\\', '\\' -replace '"', '\"') + '"' }
    $envLines += "$k=$v"
}
# UTF-8 without a byte order mark, LF line endings.
[IO.File]::WriteAllText($EnvFile, (($envLines -join "`n") + "`n"), (New-Object Text.UTF8Encoding($false)))

Info "Preparing the database"
Phx migrate

$generated = $false
$adminKept = $false
if ($Mode -eq "Fresh") {
    if (-not $AdminPassword) { $AdminPassword = (RandomPassword 14) + "Aa1"; $generated = $true }
    $makeArgs = @("-env", $EnvFile, "user:make", "--no-interaction", "--admin", "yes", "--email", $AdminEmail, "--username", $AdminUsername,
        "--name-first", "Admin", "--name-last", "User", "--password", $AdminPassword)
    # Windows PowerShell turns redirected stderr into errors, which "Stop" makes fatal.
    $ErrorActionPreference = "Continue"
    $out = (& $Exe @makeArgs 2>&1 | Out-String)
    $makeExit = $LASTEXITCODE
    $ErrorActionPreference = "Stop"
    $LASTEXITCODE = $makeExit
    if ($LASTEXITCODE -eq 0) {
        Ok "Created administrator $AdminUsername"
    } elseif ($out -notmatch 'already exists') {
        Write-Host $out
        Die "could not create the administrator"
    } else {
        # Left over from an earlier install whose database was kept.
        Warn "A user with the e-mail $AdminEmail or username $AdminUsername is already in the database"
        if (AskYesNo "Give that user the password from this install and make it an administrator" $true) {
            $ErrorActionPreference = "Continue"
            $help = (& $Exe help 2>&1 | Out-String)
            $done = $false
            if ($help -match 'user:password') {
                foreach ($ref in @($AdminEmail, $AdminUsername)) {
                    & $Exe -env $EnvFile user:password --no-interaction --user $ref --password $AdminPassword --admin yes | Out-Null
                    if ($LASTEXITCODE -eq 0) { $done = $true; break }
                }
            } else {
                # Releases before user:password: replace the user instead.
                foreach ($ref in @($AdminEmail, $AdminUsername)) { & $Exe -env $EnvFile user:delete --no-interaction --user $ref 2>&1 | Out-Null }
                & $Exe @makeArgs 2>&1 | Out-Null
                $done = ($LASTEXITCODE -eq 0)
            }
            $ErrorActionPreference = "Stop"
            if (-not $done) { Die "could not reset $AdminUsername (it may own servers); sign in with it, or run: & '$Exe' -env '$EnvFile' user:password" }
            Ok "Reset administrator $AdminUsername"
        } else {
            $generated = $false
            $adminKept = $true
            Ok "Kept the existing user; sign in with its old password"
        }
    }
}

# ---- Firewall ----

if (-not $NoFirewall -and $openPorts.Count -gt 0) {
    Get-NetFirewallRule -Group "Phoenix panel" -ErrorAction SilentlyContinue | Remove-NetFirewallRule
    New-NetFirewallRule -DisplayName "Phoenix panel (TCP $($openPorts -join ', '))" -Group "Phoenix panel" -Direction Inbound `
        -Protocol TCP -LocalPort $openPorts -Action Allow -Profile Any | Out-Null
    Ok "Opened TCP $($openPorts -join ', ') in Windows Firewall"
}

# ---- Service ----

Install-Service

$healthPort = if ($Https -in @("LetsEncrypt", "Certificate")) { $null } else { $Port }
if ($healthPort) {
    for ($i = 0; $i -lt 20; $i++) {
        try { Invoke-WebRequest -UseBasicParsing "http://127.0.0.1:$healthPort/api/phoenix/health" -TimeoutSec 2 | Out-Null; break } catch { Start-Sleep -Milliseconds 500 }
    }
}

if ($Demo) { Setup-Demo }

# ---- Done ----

Write-Host ""
Write-Host "Phoenix is ready." -ForegroundColor Green
Write-Host ""
Write-Host "  Panel:    $Url"
if ($Mode -eq "Fresh") {
    Write-Host "  Login:    $AdminUsername"
    if ($generated) { Write-Host "  Password: $AdminPassword  (shown once, change it after you sign in)" }
    if ($adminKept) { Write-Host "  Password: the one you used before" }
} else {
    Write-Host "  Sign in with your Pterodactyl account. Wings needs no changes as long as the panel keeps its address."
}
if ($Https -eq "LetsEncrypt") { Write-Host "  HTTPS:    the certificate is requested on the first visit; ports 80 and 443 must be reachable from the internet." }
if ($Https -eq "Proxy") { Write-Host "  Proxy:    forward $Url to http://127.0.0.1:$Port (pass the Host and X-Forwarded-* headers)." }
if ($Demo) {
    Write-Host "  Demo:     $DemoUsername / $DemoPassword is shown on the login page and can only look, not change anything."
    Write-Host "            Add it to a server (as owner or subuser) in the admin area to show that server."
}
Write-Host "  Config:   $EnvFile"
Write-Host "  Logs:     $LogDir\phoenix.log"
Write-Host "  Service:  Get-Service Phoenix  /  Restart-Service Phoenix"
Write-Host "  Update, repair or uninstall: run this installer again"
Write-Host ""
