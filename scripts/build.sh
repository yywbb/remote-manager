#!/bin/bash
cd "$(dirname "$0")/.."
echo "============================================"
echo "Building Remote Manager"
echo "============================================"

# Create build directory
mkdir -p build

export CGO_ENABLED=0

# Build Agent (Linux)
echo ""
echo "[1/4] Building Agent (Linux)..."
GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o build/agent ./agent || exit 1

# Build CLI (Linux)
echo "[2/4] Building CLI (Linux)..."
GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o build/cli ./cli || exit 1

# Build Relay (Linux)
echo "[3/4] Building Relay (Linux)..."
GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o build/relay ./relay || exit 1

# Build Agent (Windows)
echo "[4/4] Building Agent (Windows)..."
GOOS=windows GOARCH=amd64 go build -ldflags="-s -w" -o build/agent.exe ./agent || exit 1

echo ""
echo "============================================"
echo "Build successful!"
echo "============================================"
echo "Output files:"
ls -la build/
