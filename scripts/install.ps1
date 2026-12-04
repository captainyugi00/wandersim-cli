# Install or upgrade wandersim on Windows (PowerShell 5.1 or later).
#
#   irm https://raw.githubusercontent.com/captainyugi00/wandersim-cli/main/scripts/install.ps1 | iex
#
# Options (environment variables, or parameters when run as a script):
#   -Version vX.Y.Z   $env:INSTALL_WANDERSIM_VERSION   release to install (default: latest)
#   -Dir DIR          $env:INSTALL_WANDERSIM_DIR       install directory
#                                                      (default: %LOCALAPPDATA%\Programs\wandersim)
#   -NoSetup          $env:INSTALL_WANDERSIM_NO_SETUP=1  skip `wandersim setup` (sidecar Python, obscura)
#   -NoPath           $env:INSTALL_WANDERSIM_NO_PATH=1   leave the user PATH alone
#
# The variables are not prefixed WANDERSIM_: that prefix is reserved for
# the CLI's own configuration overrides.
#
# Re-running upgrades in place. If cosign is installed and the release
# ships a signature for checksums.txt, the signature is verified too.
param(
    [string]$Version = $env:INSTALL_WANDERSIM_VERSION,
    [string]$Dir = $env:INSTALL_WANDERSIM_DIR,
    [switch]$NoSetup = [bool]$env:INSTALL_WANDERSIM_NO_SETUP,
    [switch]$NoPath = [bool]$env:INSTALL_WANDERSIM_NO_PATH
)

function Install-Wandersim {
    param([string]$Version, [string]$Dir, [bool]$NoSetup, [bool]$NoPath)

    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # Invoke-WebRequest is slow with a progress bar
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $repo = 'captainyugi00/wandersim-cli'
    $binary = 'wandersim'
    $base = "https://github.com/$repo/releases"
    $identity = "^https://github.com/$repo/\.github/workflows/release\.yml@"
    $issuer = 'https://token.actions.githubusercontent.com'

    function Write-Step([string]$msg) { Write-Output "wandersim-install: $msg" }
    function Get-Url([string]$url, [string]$out) { Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $out }
    # Native stderr redirected under 'Stop' throws in PowerShell 5.1, so
    # captured native runs use 'Continue' and check $LASTEXITCODE.
    function Invoke-Native([scriptblock]$run) {
        $ErrorActionPreference = 'Continue'
        $out = & $run 2>&1 | Out-String
        return @{ Code = $LASTEXITCODE; Output = $out }
    }

    if (-not $Dir) { $Dir = Join-Path $env:LOCALAPPDATA 'Programs\wandersim' }

    $cpu = $env:PROCESSOR_ARCHITEW6432
    if (-not $cpu) { $cpu = $env:PROCESSOR_ARCHITECTURE }
    switch ($cpu) {
        'AMD64' { $arch = 'amd64' }
        'ARM64' { $arch = 'arm64' }
        default { throw "wandersim-install: unsupported architecture $cpu" }
    }

    $tmp = Join-Path ([IO.Path]::GetTempPath()) ("wandersim-" + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $tmp | Out-Null
    try {
        $sums = Join-Path $tmp 'checksums.txt'
        # Without a pinned version, checksums.txt of the latest release (a
        # plain redirect, no API token) names the archive and the version.
        if (-not $Version) {
            Write-Step 'resolving the latest release'
            Get-Url "$base/latest/download/checksums.txt" $sums
            $line = Get-Content $sums | Where-Object { $_ -match "_windows_$arch\.zip$" } | Select-Object -First 1
            if (-not $line) { throw "wandersim-install: the latest release has no archive for windows/$arch" }
            $name = ($line -split '\s+')[1]
            $Version = $name.Substring($binary.Length + 1, $name.Length - $binary.Length - 1 - "_windows_$arch.zip".Length)
        }
        if (-not $Version.StartsWith('v')) { $Version = "v$Version" }
        $archive = "${binary}_$($Version.Substring(1))_windows_$arch.zip"
        $url = "$base/download/$Version"

        Write-Step "installing $binary $Version (windows/$arch) into $Dir"
        Get-Url "$url/checksums.txt" $sums
        $zip = Join-Path $tmp $archive
        Get-Url "$url/$archive" $zip

        if (Get-Command cosign -ErrorAction SilentlyContinue) {
            $bundle = Join-Path $tmp 'checksums.txt.sigstore.json'
            $signed = $true
            try { Get-Url "$url/checksums.txt.sigstore.json" $bundle } catch { $signed = $false }
            if ($signed) {
                $r = Invoke-Native { & cosign verify-blob --bundle $bundle --certificate-identity-regexp $identity --certificate-oidc-issuer $issuer $sums }
                if ($r.Code -ne 0) { throw 'wandersim-install: the cosign signature of checksums.txt does not verify' }
                Write-Step 'cosign signature of checksums.txt verified'
            } else {
                Write-Step "note: release $Version has no cosign signature; skipped"
            }
        } else {
            Write-Step 'note: cosign not found; skipped the signature check (sha-256 is still verified)'
        }

        $want = $null
        foreach ($l in Get-Content $sums) {
            $f = $l -split '\s+'
            if ($f.Count -ge 2 -and $f[1] -eq $archive) { $want = $f[0] }
        }
        if (-not $want) { throw "wandersim-install: checksums.txt has no entry for $archive" }
        $got = (Get-FileHash -Algorithm SHA256 -Path $zip).Hash.ToLowerInvariant()
        if ($got -ne $want.ToLowerInvariant()) { throw "wandersim-install: sha-256 mismatch for ${archive}: want $want, got $got" }
        Write-Step 'sha-256 verified'

        $x = Join-Path $tmp 'x'
        Expand-Archive -Path $zip -DestinationPath $x -Force
        $new = Join-Path $x "$binary.exe"
        if (-not (Test-Path $new)) { throw "wandersim-install: $archive has no $binary.exe" }

        New-Item -ItemType Directory -Force -Path $Dir | Out-Null
        $exe = Join-Path $Dir "$binary.exe"
        # A running exe cannot be overwritten on Windows, only renamed.
        $old = "$exe.old"
        if (Test-Path $old) { Remove-Item -Force $old -ErrorAction SilentlyContinue }
        if (Test-Path $exe) { Move-Item -Force $exe $old }
        Copy-Item -Force $new $exe
        if (Test-Path $old) { Remove-Item -Force $old -ErrorAction SilentlyContinue }
    } finally {
        Remove-Item -Recurse -Force $tmp -ErrorAction SilentlyContinue
    }

    if (-not $NoPath) {
        $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
        $parts = @()
        if ($userPath) { $parts = $userPath -split ';' | Where-Object { $_ } }
        if ($parts -notcontains $Dir) {
            [Environment]::SetEnvironmentVariable('Path', (@($parts) + $Dir) -join ';', 'User')
            Write-Step "added $Dir to your user PATH (new terminals pick it up)"
        }
        if (($env:Path -split ';') -notcontains $Dir) { $env:Path = "$env:Path;$Dir" }
    }

    & $exe --version
    if ($LASTEXITCODE -ne 0) { throw "wandersim-install: $exe --version failed" }

    # Releases that know `setup` list it in their help; older ones would
    # start the interactive shell instead.
    if (-not $NoSetup) {
        $help = Invoke-Native { & $exe --help }
        if ($help.Output -match 'setup') {
            & $exe setup
            if ($LASTEXITCODE -ne 0) { Write-Step "note: setup did not finish; run '$binary setup' or '$binary doctor' later" }
        }
    }
    Write-Step "done: run '$binary' to start"
}

Install-Wandersim -Version $Version -Dir $Dir -NoSetup:$NoSetup -NoPath:$NoPath
