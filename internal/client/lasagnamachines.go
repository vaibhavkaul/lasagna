package client

import (
	"errors"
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
	path := "/machines/lasagna"
	if req.Agent != "" && req.Agent != "claude" {
		// An older daemon would silently ignore the new JSON field.
		path += "/agent"
	}
	err := c.doLong(http.MethodPost, path, req, &out)
	var status *StatusError
	if req.Agent != "" && req.Agent != "claude" && errors.As(err, &status) && status.Msg == "404 page not found" {
		return out, errors.New("update the local Lasagna daemon to provision a machine with " + api.MachineAgentName(req.Agent))
	}
	return out, err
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
