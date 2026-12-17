package client

import (
	"net/http"
	"net/url"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Cloud Lasagna machines (docs/cloud-machines.md).

func machinePath(provider, id string) string {
	return "/machines/cloud/" + url.PathEscape(provider) + "/" + url.PathEscape(id) + "/machine"
}

// MakeMachine is POST /machines/lasagna: make a box a Lasagna machine.
func (c *Client) MakeMachine(req api.MakeMachine) (api.MachineSetup, error) {
	var out api.MachineSetup
	return out, c.doLong(http.MethodPost, "/machines/lasagna", req, &out)
}

// AdoptableBoxes is GET /machines/adoptable.
func (c *Client) AdoptableBoxes() ([]api.AdoptableBox, error) {
	var out []api.AdoptableBox
	return out, c.do(http.MethodGet, "/machines/adoptable", nil, &out)
}

// SSHHosts is GET /machines/ssh-hosts.
func (c *Client) SSHHosts() ([]api.SSHHostOption, error) {
	var out []api.SSHHostOption
	return out, c.do(http.MethodGet, "/machines/ssh-hosts", nil, &out)
}

// SSHHostKey is POST /machines/ssh-hosts/hostkey: the key an SSH host
// shows, to confirm before it's added.
func (c *Client) SSHHostKey(alias string) (api.SSHHostKey, error) {
	var out api.SSHHostKey
	return out, c.doLong(http.MethodPost, "/machines/ssh-hosts/hostkey", api.SSHHostKeyRequest{Alias: alias}, &out)
}

// RepoOptions is GET /machines/repo-options.
func (c *Client) RepoOptions() ([]api.RepoOption, error) {
	var out []api.RepoOption
	return out, c.do(http.MethodGet, "/machines/repo-options", nil, &out)
}

// ClaudeInventory is GET /machines/claude-setup.
func (c *Client) ClaudeInventory() (api.ClaudeInventory, error) {
	var out api.ClaudeInventory
	return out, c.do(http.MethodGet, "/machines/claude-setup", nil, &out)
}

// MachineSetup is GET .../machine.
func (c *Client) MachineSetup(provider, id string) (api.MachineSetup, error) {
	var out api.MachineSetup
	return out, c.do(http.MethodGet, machinePath(provider, id), nil, &out)
}

// ResumeMachine is POST .../machine/resume: run the stages again from the
// first that isn't done.
func (c *Client) ResumeMachine(provider, id string) (api.MachineSetup, error) {
	var out api.MachineSetup
	return out, c.doLong(http.MethodPost, machinePath(provider, id)+"/resume", nil, &out)
}

// WakeMachine is POST .../machine/wake.
func (c *Client) WakeMachine(provider, id string) (api.MachineSetup, error) {
	var out api.MachineSetup
	return out, c.doLong(http.MethodPost, machinePath(provider, id)+"/wake", nil, &out)
}

// SleepMachineNow is POST .../machine/sleep-now; force sleeps it even
// with a work running there.
func (c *Client) SleepMachineNow(provider, id string, force bool) (api.MachineSetup, error) {
	var out api.MachineSetup
	q := ""
	if force {
		q = "?force=1"
	}
	return out, c.do(http.MethodPost, machinePath(provider, id)+"/sleep-now"+q, nil, &out)
}

// SetMachineSleep is PUT .../machine/sleep.
func (c *Client) SetMachineSleep(provider, id string, minutes int) (api.MachineSetup, error) {
	var out api.MachineSetup
	return out, c.do(http.MethodPut, machinePath(provider, id)+"/sleep", api.SetSleep{SleepMinutes: minutes}, &out)
}

// MachineSignIns is GET .../machine/signin; probe asks the box again.
func (c *Client) MachineSignIns(provider, id string, probe bool) (api.MachineSignIns, error) {
	var out api.MachineSignIns
	q := ""
	if probe {
		q = "?probe=1"
	}
	return out, c.do(http.MethodGet, machinePath(provider, id)+"/signin"+q, nil, &out)
}

// StartSignIn is POST .../machine/signin/{github|claude}.
func (c *Client) StartSignIn(provider, id, tool string, req api.StartSignIn) (api.SignIn, error) {
	var out api.SignIn
	return out, c.doLong(http.MethodPost, machinePath(provider, id)+"/signin/"+url.PathEscape(tool), req, &out)
}

// SendClaudeCode is POST .../machine/signin/claude/code.
func (c *Client) SendClaudeCode(provider, id, code string) (api.SignIn, error) {
	var out api.SignIn
	return out, c.doLong(http.MethodPost, machinePath(provider, id)+"/signin/claude/code", api.SignInCode{Code: code}, &out)
}

// CloneRepos is POST .../machine/repos.
func (c *Client) CloneRepos(provider, id string, req api.MachineRepos) (api.MachineSetup, error) {
	var out api.MachineSetup
	return out, c.doLong(http.MethodPost, machinePath(provider, id)+"/repos", req, &out)
}

// CopyClaude is POST .../machine/claude-setup.
func (c *Client) CopyClaude(provider, id string, items []string) (api.MachineSetup, error) {
	var out api.MachineSetup
	if items == nil {
		items = []string{}
	}
	return out, c.doLong(http.MethodPost, machinePath(provider, id)+"/claude-setup", api.CopyClaude{Items: items}, &out)
}

// CheckMachine is POST .../machine/check.
func (c *Client) CheckMachine(provider, id string) (api.MachineSetup, error) {
	var out api.MachineSetup
	return out, c.doLong(http.MethodPost, machinePath(provider, id)+"/check", nil, &out)
}

// FixMachineCheck is POST .../machine/check/fix.
func (c *Client) FixMachineCheck(provider, id, name string) (api.MachineSetup, error) {
	var out api.MachineSetup
	return out, c.doLong(http.MethodPost, machinePath(provider, id)+"/check/fix", api.FixCheck{Name: name}, &out)
}
