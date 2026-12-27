package daemon

import "testing"

func TestListenerCommand(t *testing.T) {
	tests := []struct {
		command string
		want    string
	}{
		{"node /work/node_modules/.bin/vite --host 0.0.0.0 --token secret", "vite"},
		{"/usr/bin/node /work/node_modules/vite/bin/vite.js --port 5173", "vite"},
		{"node /work/node_modules/next/dist/bin/next dev --secret value", "next dev"},
		{"/usr/local/bin/next start -p 3000", "next start"},
		{"python3 -m http.server 8000", "python -m http.server"},
		{"/venv/bin/python3.11 -m uvicorn app:app --reload", "python -m uvicorn"},
		{"python -m flask run --debug", "flask run"},
		{"/venv/bin/uvicorn app:app --port 8000", "uvicorn"},
		{"http-server ./public", "http-server"},
		{"flask run --port 5000", "flask run"},
		{"node /work/server.js --token secret", "node server.js"},
		{"bun run /work/api.ts --token secret", "bun api.ts"},
		{"deno run /work/server.ts --allow-net", "deno server.ts"},
		{"python3 /work/app.py --password secret", "python app.py"},
		{"", ""},
		{"unknown --token secret", ""},
		{"node -e 'secret payload'", ""},
		{"python -c 'secret payload'", ""},
		{"python -m private_module secret", ""},
		{"next arbitrary secret", ""},
		{"flask arbitrary secret", ""},
		{"node --inspect server.js", ""},
		{"deno eval secret", ""},
		{"bun run --watch server.ts", ""},
		{"node https://example.com/secret.js", ""},
		{"node 'secret.js'", ""},
		{"node /work/$(secret).js", ""},
		{"node /work/secret;payload.js", ""},
		{"node /work/" + string(make([]byte, 70)) + ".js", ""},
		{"node /work/" + "abcdefghijklmnopqrstuvwxyzabcdefghijklmnopqrstuvwxyzabcdefghijklmnop.js", ""},
	}
	for _, tt := range tests {
		t.Run(tt.command, func(t *testing.T) {
			if got := listenerCommand(tt.command); got != tt.want {
				t.Errorf("listenerCommand() = %q, want %q", got, tt.want)
			}
		})
	}
}
