$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    go test -buildvcs=false ./...
    if ($LASTEXITCODE -ne 0) { throw 'Tests failed.' }
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    go build -buildvcs=false -trimpath '-ldflags=-s -w' -o ..\RoadStores.exe .
    if ($LASTEXITCODE -ne 0) { throw 'Windows build failed.' }
} finally {
    Pop-Location
}
