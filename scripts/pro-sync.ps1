param(
    [Parameter(Mandatory = $true, Position = 0)]
    [ValidateSet("inspect-local", "export", "validate", "push", "pull")]
    [string]$Command,

    [Parameter(ValueFromRemainingArguments = $true)]
    [string[]]$RestArgs
)

$ErrorActionPreference = "Stop"
$scriptPath = Join-Path $PSScriptRoot "pro-sync.py"
if (-not (Test-Path $scriptPath)) {
    throw "Missing pro-sync.py at $scriptPath"
}

& python $scriptPath $Command @RestArgs
exit $LASTEXITCODE
