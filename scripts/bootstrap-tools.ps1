$ErrorActionPreference = "Stop"

Write-Host "Installing golangci-lint..."
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
if ($LASTEXITCODE -ne 0) {
    throw "failed to install golangci-lint"
}

Write-Host "Installing typos-cli..."
cargo install typos-cli
if ($LASTEXITCODE -ne 0) {
    throw "failed to install typos-cli via cargo. Install Rust/Cargo first or install typos manually"
}

Write-Host "Tool bootstrap completed"
