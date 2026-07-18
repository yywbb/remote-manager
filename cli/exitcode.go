package main

// remoteExitCode reads the Agent command status from a decoded protocol result.
func remoteExitCode(result map[string]interface{}) (int, bool) {
	value, ok := result["returncode"]
	if !ok {
		return 0, false
	}

	switch code := value.(type) {
	case float64:
		return int(code), true
	case int:
		return code, true
	case int32:
		return int(code), true
	case int64:
		return int(code), true
	default:
		return 0, false
	}
}

// remoteResultError reads command failures that older Agents embed in Result.
func remoteResultError(result map[string]interface{}) (string, bool) {
	value, ok := result["error"]
	if !ok {
		return "", false
	}

	message, ok := value.(string)
	if !ok || message == "" {
		return "", false
	}
	return message, true
}

// processExitCode maps remote status values to the portable process-exit range.
func processExitCode(remoteCode int) int {
	if remoteCode >= 1 && remoteCode <= 255 {
		return remoteCode
	}
	return 1
}
