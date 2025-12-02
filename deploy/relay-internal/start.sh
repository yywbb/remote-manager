#!/bin/bash
echo "Starting Internal Relay Server..."
chmod +x relay
./relay -port 8852 -key internal-api-key-12345
