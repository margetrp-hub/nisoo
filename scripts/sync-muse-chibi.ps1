param(
    [Parameter(ValueFromRemainingArguments = $true)]
    [string[]]$RestArgs
)

$ErrorActionPreference = "Stop"
$scriptPath = Join-Path $PSScriptRoot "sync-muse-chibi.py"
if (-not (Test-Path $scriptPath)) {
    throw "Missing sync-muse-chibi.py at $scriptPath"
}

& python $scriptPath @RestArgs
exit $LASTEXITCODE
