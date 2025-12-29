#!/bin/bash

# Build the custom sandbox image
docker build -t rce-sandbox:latest -f Dockerfile .

echo "Sandbox image built successfully"
echo "Run: docker images | grep rce-sandbox to verify"
