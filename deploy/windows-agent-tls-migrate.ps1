[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [ValidateSet('inspect', 'apply', 'rollback')]
    [string]$Mode,

    [Parameter(Mandatory = $true)]
    [string]$ConfigPath,

    [string]$Server,

    [string]$BackupPath
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

function Read-AgentConfig {
    param([string]$Path)

    if (-not (Test-Path -LiteralPath $Path -PathType Leaf)) {
        throw "Config not found: $Path"
    }
    return [System.IO.File]::ReadAllText($Path) | ConvertFrom-Json
}

function Assert-HttpsServer {
    param([string]$Value)

    $uri = $null
    if (-not [System.Uri]::TryCreate($Value, [System.UriKind]::Absolute, [ref]$uri) -or $uri.Scheme -ne 'https') {
        throw "Server must be an absolute https URL: $Value"
    }
}

function Write-ConfigTemp {
    param(
        [object]$Config,
        [string]$Path,
        [string]$ExpectedServer
    )

    $json = $Config | ConvertTo-Json -Depth 20
    $utf8NoBom = New-Object System.Text.UTF8Encoding($false)
    [System.IO.File]::WriteAllText($Path, $json, $utf8NoBom)
    $check = Read-AgentConfig -Path $Path
    if ($check.server -ne $ExpectedServer) {
        throw "Temporary config validation failed: $Path"
    }
}

function Apply-HttpsConfig {
    param(
        [string]$Path,
        [string]$NewServer
    )

    Assert-HttpsServer -Value $NewServer
    $config = Read-AgentConfig -Path $Path
    if ($config.server -eq $NewServer) {
        throw 'Config is already set to the requested HTTPS server'
    }

    $stamp = (Get-Date).ToUniversalTime().ToString('yyyyMMddTHHmmssZ')
    $tempPath = "$Path.tmp-tls-$stamp"
    $backup = "$Path.bak-tls-$stamp"
    $config.server = $NewServer
    Write-ConfigTemp -Config $config -Path $tempPath -ExpectedServer $NewServer

    [System.IO.File]::Replace($tempPath, $Path, $backup, $true)
    $final = Read-AgentConfig -Path $Path
    if ($final.server -ne $NewServer) {
        throw 'Final HTTPS config validation failed'
    }

    Write-Output "BACKUP=$backup"
    Write-Output "SERVER=$($final.server)"
}

function Restore-AgentConfig {
    param(
        [string]$Path,
        [string]$SourceBackup
    )

    if ([string]::IsNullOrWhiteSpace($SourceBackup)) {
        throw 'BackupPath is required for rollback mode'
    }
    $backupConfig = Read-AgentConfig -Path $SourceBackup
    if ([string]::IsNullOrWhiteSpace([string]$backupConfig.server)) {
        throw "Backup has no server field: $SourceBackup"
    }

    $stamp = (Get-Date).ToUniversalTime().ToString('yyyyMMddTHHmmssZ')
    $tempPath = "$Path.tmp-rollback-$stamp"
    $rollbackBackup = "$Path.bak-before-rollback-$stamp"
    [System.IO.File]::WriteAllText(
        $tempPath,
        [System.IO.File]::ReadAllText($SourceBackup),
        (New-Object System.Text.UTF8Encoding($false))
    )
    $tempConfig = Read-AgentConfig -Path $tempPath
    if ($tempConfig.server -ne $backupConfig.server) {
        throw 'Rollback temporary config validation failed'
    }

    [System.IO.File]::Replace($tempPath, $Path, $rollbackBackup, $true)
    $final = Read-AgentConfig -Path $Path
    if ($final.server -ne $backupConfig.server) {
        throw 'Rollback final config validation failed'
    }

    Write-Output "ROLLBACK_BACKUP=$rollbackBackup"
    Write-Output "SERVER=$($final.server)"
}

try {
    switch ($Mode) {
        'inspect' {
            $config = Read-AgentConfig -Path $ConfigPath
            Write-Output "SERVER=$($config.server)"
            Get-ChildItem -Path "$ConfigPath.bak-tls-*" -ErrorAction SilentlyContinue |
                Sort-Object LastWriteTimeUtc -Descending |
                Select-Object -First 5 |
                ForEach-Object { Write-Output "BACKUP=$($_.FullName)" }
        }
        'apply' {
            if ([string]::IsNullOrWhiteSpace($Server)) {
                throw 'Server is required for apply mode'
            }
            Apply-HttpsConfig -Path $ConfigPath -NewServer $Server
        }
        'rollback' {
            Restore-AgentConfig -Path $ConfigPath -SourceBackup $BackupPath
        }
    }
} catch {
    Write-Output "ERROR=$($_.Exception.GetType().FullName): $($_.Exception.Message)"
    exit 1
}
