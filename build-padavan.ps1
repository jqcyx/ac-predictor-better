$ErrorActionPreference = 'Stop'

Push-Location -LiteralPath $PSScriptRoot
try {
    $goRoot = go env GOROOT
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

    $runtimeSource = Join-Path $goRoot 'src/runtime/defs_linux_mipsx.go'
    $buildDirectory = Join-Path $PSScriptRoot 'build'
    $overlayDirectory = Join-Path $buildDirectory 'padavan-runtime'
    New-Item -ItemType Directory -Path $overlayDirectory -Force | Out-Null

    # The MIPS Linux ABI uses errno 89 for ENOSYS. Go 1.26.0 needs this
    # value to fall back when an older kernel lacks the 64-bit time syscalls.
    $source = [IO.File]::ReadAllText($runtimeSource)
    $overlaySource = Join-Path $overlayDirectory 'defs_linux_mipsx.go'
    $overlayPath = Join-Path $overlayDirectory 'mips-errno.json'
    $incorrectErrno = '_ENOSYS\s*=\s*0x26\b'
    if ($source -match $incorrectErrno) {
        [IO.File]::WriteAllText($overlaySource, ($source -replace $incorrectErrno, '_ENOSYS = 89'))
    } elseif ($source -match '_ENOSYS\s*=\s*(89|0x59)\b') {
        [IO.File]::WriteAllText($overlaySource, $source)
    } else {
        throw 'Unexpected MIPS ENOSYS definition. Check the installed Go runtime before building.'
    }
    $overlay = @{Replace = @{$runtimeSource = $overlaySource}} | ConvertTo-Json -Compress
    [IO.File]::WriteAllText($overlayPath, $overlay)

    $env:CGO_ENABLED = '0'
    $env:GOOS = 'linux'
    $env:GOARCH = 'mipsle'
    $env:GOMIPS = 'softfloat'
    go build -overlay $overlayPath -trimpath -ldflags '-s -w' -o (Join-Path $buildDirectory 'ac-predictor-padavan') .
    exit $LASTEXITCODE
} finally {
    Pop-Location
}
