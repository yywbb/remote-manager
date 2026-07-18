#!/bin/bash
echo "Starting Internal Relay Server..."
chmod +x relay
./relay -port 8852 -key YOUR_PROXY_AGENT_KEY
