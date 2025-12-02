#!/bin/bash
echo "Starting Agent-A (Jump Host)..."
chmod +x agent
./agent -config config.json
