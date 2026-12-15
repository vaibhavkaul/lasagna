package web

import "testing"

// TestWorkHash bundles src/route.ts with a few checks and runs them in
// node: the web UI's address names a work as #work=<id> (and still reads
// the older #w=<id>), so a work can open in a tab of its own. Skipped
// where node isn't installed.
func TestWorkHash(t *testing.T) {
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
	runChecks(t, "route_check.ts", checks)
}
