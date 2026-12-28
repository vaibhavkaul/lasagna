package daemon

import (
	"path"
	"regexp"
	"strings"
)

var (
	listenerPython = regexp.MustCompile(`^python(3(\.[0-9]{1,2})?)?$`)
	listenerScript = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,59}\.(js|mjs|cjs|ts|tsx|py)$`)
)

// listenerCommand summarizes only recognizable server commands and script names.
// Command lines from ps and /proc may contain credentials, so never return their
// arguments or paths. Unknown commands are left to the process-name fallback.
func listenerCommand(command string) string {
	args := strings.Fields(command)
	if len(args) == 0 {
		return ""
	}
	exe := path.Base(args[0])
	switch exe {
	case "vite", "http-server", "uvicorn":
		return exe
	case "next":
		if len(args) > 1 && (args[1] == "dev" || args[1] == "start") {
			return "next " + args[1]
		}
		return ""
	case "flask":
		if len(args) > 1 && args[1] == "run" {
			return "flask run"
		}
		return ""
	}

	runtime := ""
	switch exe {
	case "node", "nodejs":
		runtime = "node"
	case "bun", "deno":
		runtime = exe
	default:
		if listenerPython.MatchString(exe) {
			runtime = "python"
		}
	}
	if runtime == "" || len(args) < 2 {
		return ""
	}
	if runtime == "python" && args[1] == "-m" {
		if len(args) < 3 {
			return ""
		}
		switch args[2] {
		case "http.server", "uvicorn":
			return "python -m " + args[2]
		case "flask":
			if len(args) > 3 && args[3] == "run" {
				return "flask run"
			}
		}
		return ""
	}

	i := 1
	if (runtime == "bun" || runtime == "deno") && args[i] == "run" {
		i++
	}
	if i >= len(args) {
		return ""
	}
	script := args[i]
	// Reject shell syntax, URLs and flags before inspecting the basename.
	if strings.HasPrefix(script, "-") || strings.ContainsAny(script, `:$`+"`"+`;&|<>(){}"'\\`) {
		return ""
	}
	base := path.Base(script)
	switch {
	case base == "vite" || strings.HasSuffix(script, "/vite/bin/vite.js"):
		return "vite"
	case base == "http-server":
		return "http-server"
	case base == "uvicorn":
		return "uvicorn"
	case base == "next" || strings.HasSuffix(script, "/next/dist/bin/next"):
		if i+1 < len(args) && (args[i+1] == "dev" || args[i+1] == "start") {
			return "next " + args[i+1]
		}
		return ""
	}
	if !listenerScript.MatchString(base) {
		return ""
	}
	ext := path.Ext(base)
	if runtime == "python" && ext != ".py" || runtime != "python" && ext == ".py" {
		return ""
	}
	return runtime + " " + base
}
