# Scripts Directory

This directory contains maintenance and deployment scripts for the Remote Manager project.

## Available Scripts

### Windows (`.bat`)

- **`deploy_relay.bat`**: 
  - Builds the Relay Server for Linux.
  - Deploys it to the remote server via SSH/SCP.
  - Updates the Web UI resources.
  - Restarts the service.

- **`release.bat`**:
  - Automates the Agent release process.
  - Bumps the version number in `build.bat`.
  - Builds all binaries (Agent, CLI, Relay).
  - Uploads the new Agent binary to MinIO.
  - Updates the version registry (`versions.json`) on the Relay Server.

### Linux (`.sh`)

- **`build.sh`**:
  - Linux equivalent of the root `build.bat`.
  - Builds Agent, CLI, and Relay binaries for Linux.
  - Builds Agent for Windows.

## Usage

You can run these scripts from this directory or any other, as they automatically adjust their working directory to the project root.

```cmd
.\scripts\release.bat
```
