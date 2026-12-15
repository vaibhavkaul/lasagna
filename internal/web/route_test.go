package web

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/evanw/esbuild/pkg/api"
)

// TestWorkHash bundles src/route.ts with a few checks and runs them in
// node: the web UI's address names a work as #work=<id> (and still reads
// the older #w=<id>), so a work can open in a tab of its own. Skipped
// where node isn't installed.
func TestWorkHash(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node isn't installed")
	}
	// A version manager's shim can be on PATH with no Node behind it.
	if exec.Command(node, "--version").Run() != nil {
		t.Skip("node doesn't run here")
	}
	_, file, _, _ := runtime.Caller(0)
	src := filepath.Join(filepath.Dir(file), "src")
	checks := `
import { workFromHash, workFromLocation, workHash } from './route';
const eq = (got: string, want: string) => { if (got !== want) throw new Error(JSON.stringify(got) + ' != ' + JSON.stringify(want)); };
eq(workFromHash(''), '');
eq(workFromHash('#'), '');
eq(workFromHash('#work=w-324c'), 'w-324c');
eq(workFromHash('#w=w-324c'), 'w-324c');
eq(workFromHash('#work=mini%3Aw-92fa'), 'mini:w-92fa');
eq(workFromHash('#other=1&work=w-cac8'), 'w-cac8');
eq(workHash('mini:w-92fa'), '#work=mini%3Aw-92fa');
eq(workFromHash(workHash('mini:w-92fa')), 'mini:w-92fa');
eq(workHash(''), '');
eq(workFromLocation('?work=w-324c', ''), 'w-324c');
eq(workFromLocation('?work=w-324c', '#work=w-cac8'), 'w-cac8');
eq(workFromLocation('', ''), '');
console.log('ok');
`
	res := api.Build(api.BuildOptions{
		Stdin:    &api.StdinOptions{Contents: checks, ResolveDir: src, Loader: api.LoaderTS, Sourcefile: "route_check.ts"},
		Bundle:   true,
		Format:   api.FormatIIFE,
		Platform: api.PlatformNode,
		LogLevel: api.LogLevelSilent,
	})
	if len(res.Errors) > 0 {
		t.Fatalf("bundling: %v", res.Errors[0].Text)
	}
	cmd := exec.Command(node)
	cmd.Stdin = strings.NewReader(string(res.OutputFiles[0].Contents))
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("route checks failed: %v\n%s", err, out)
	}
}
