#!/bin/bash
echo "Starting Agent-B (Internal Target)..."
chmod +x agent
./agent -config config.json
