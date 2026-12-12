#!/bin/bash
# Build release artifacts locally
# Usage: ./scripts/build-release.sh [version]
# Example: ./scripts/build-release.sh 0.3.1

set -euo pipefail

# Get version from argument or mink.go
if [ $# -ge 1 ]; then
    VERSION="$1"
else
    VERSION=$(grep 'const Version' mink.go | sed 's/.*"\(.*\)".*/\1/')
fi

echo "Building mink $VERSION..."

# Clean dist directory
rm -rf dist
mkdir -p dist

# Build for each platform
for os in linux darwin; do
    for arch in amd64 arm64; do
        name="mink_${VERSION}_${os}_${arch}"
        echo "Building $name..."
        
        mkdir -p "dist/$name"
        CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build \
            -trimpath -buildvcs=false -ldflags "-s -w" \
            -o "dist/$name/mink" ./cmd/mink
        
        cp LICENSE README.md "dist/$name/"
        tar -C dist -czf "dist/$name.tar.gz" "$name"
        rm -rf "dist/$name"
    done
done

# Generate checksums
(cd dist && sha256sum mink_*.tar.gz > checksums.txt)

echo ""
echo "Build complete. Artifacts in dist/:"
ls -lh dist/
echo ""
echo "Checksums:"
cat dist/checksums.txt
