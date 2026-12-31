// Package cloud makes machines at cloud providers: build boxes, where a
// Mac's builds and tests run, and cloud Lasagna machines, where agents
// run under their own daemon. A provider makes, starts, stops and
// deletes them, and runs a command on one.
package cloud

import (
	"context"
	"errors"
	"time"
)

// Label marks the machines Lasagna made, so a provider's list holds only
// those.
const (
	Label      = "lasagna"
	LabelName  = "lasagna.name"
	LabelRepos = "lasagna.repos"
)

// DefaultDiskGiB is a new machine's disk: room for a few repos and their
// builds.
const DefaultDiskGiB = 20

// DefaultAutoStopMinutes is how long a machine may sit idle before the
// provider stops it.
const DefaultAutoStopMinutes = 60

// Spec is a machine to make.
type Spec struct {
	Name            string
	VCPU            int
	MemoryGiB       int
	DiskGiB         int
	AutoStopMinutes int
	Labels          map[string]string
	// Docker asks for a machine whose image runs Docker Engine.
	Docker bool
	// Image is an image of the person's own to start from, by name, for a
	// provider that has them. It has to run Docker Engine too. One that
	// isn't ready there is passed over.
	Image string
}

// DockerReady is a provider that reports whether Docker Engine is up on a
// machine made with Spec.Docker.
type DockerReady interface {
	// DockerState is the engine's state ("ready", "starting", "failed",
	// "not_present"…) and, when there is one, why.
	DockerState(ctx context.Context, id string) (state, reason string, err error)
}

// Machine states, the provider's own mapped to these.
const (
	Starting = "starting"
	Running  = "running"
	Stopping = "stopping"
	Stopped  = "stopped"
	Failed   = "failed"
	Deleting = "deleting"
	Gone     = "gone"
)

// Machine is a machine at a provider.
type Machine struct {
	ID              string
	Name            string
	State           string
	VCPU            int
	MemoryGiB       int
	DiskGiB         int
	AutoStopMinutes int
	Labels          map[string]string
	CreatedAt       time.Time
	StartedAt       time.Time
	Error           string
	// Ephemeral is a machine that loses its disk when it stops, so it can
	// never sleep.
	Ephemeral bool
}

// Account is who a key acts as, and the largest machine it may make (0
// when the provider doesn't say).
type Account struct {
	Name         string
	MaxVCPU      int
	MaxMemoryGiB int
}

// Result is a command's exit code and its output (stdout and stderr in
// order).
type Result struct {
	ExitCode int
	Output   string
}

// Provider is a cloud provider.
type Provider interface {
	Name() string
	// Check proves the key works with one cheap call, and says who it is.
	Check(ctx context.Context) (Account, error)
	Create(ctx context.Context, spec Spec) (Machine, error)
	Get(ctx context.Context, id string) (Machine, error)
	// List is Lasagna's machines only (those carrying Label).
	List(ctx context.Context) ([]Machine, error)
	Start(ctx context.Context, id string) error
	Stop(ctx context.Context, id string) error
	Delete(ctx context.Context, id string) error
	// Run runs a shell command on a running machine and waits for it.
	Run(ctx context.Context, id, command string, timeout time.Duration) (Result, error)
	// Price is what a machine of that size costs an hour, in US dollars,
	// and the per-unit prices it's made of.
	Price(vcpu, memoryGiB, diskGiB int) float64
	UnitPrices() (perVCPU, perGiBMem float64)
	// DiskPrice is what disk costs an hour per GiB past freeGiB, which is
	// billed while a machine is stopped too; 0 when unknown.
	DiskPrice() (perGiBHour float64, freeGiB int)
	// SSH is how to log in to a running machine: the provider's gateway and
	// a login that may carry a short-lived token (valid until Expires).
	SSH(ctx context.Context, id string) (SSHLogin, error)
	// KeepAlive resets the machine's idle timer, so the provider doesn't
	// stop it while a command runs.
	KeepAlive(ctx context.Context, id string) error
}

// SSHLogin is how ssh reaches a machine.
type SSHLogin struct {
	Host    string
	Port    int
	User    string
	Expires time.Time
	// IdentityFile is the private key to log in with, when the machine
	// needs one of its own (empty: ssh's defaults, or none for a gateway
	// that takes a token in the login).
	IdentityFile string
	// ProxyCommand reaches the machine through something else (a bastion,
	// AWS Session Manager); empty connects directly.
	ProxyCommand string
	// HostKeyAlias and KnownHostsFile, when set, pin the machine's host
	// key under that name in that file, not under its address: an EC2
	// machine gets a new IP when it starts again, and IPs are reused.
	HostKeyAlias   string
	KnownHostsFile string
	// PinOnFirstUse lets ssh store the host key the first time it
	// connects, then requires it (StrictHostKeyChecking accept-new until a
	// key is stored, yes after). Only a host whose key Lasagna can't learn
	// beforehand sets it; every other host's key is pinned before the
	// first connection and checked with StrictHostKeyChecking yes.
	PinOnFirstUse bool
	// ReverseForward says the machine's sshd allows remote forwards
	// (ssh -R), so a Lasagna machine reaches its main through one. Without
	// it (Daytona's gateway refuses them) Lasagna relays over the ssh
	// session's stdin and stdout instead.
	ReverseForward bool
}

// StoppedPrice is what a stopped machine with diskGiB of disk costs an
// hour at p: its disk past the free part.
func StoppedPrice(p Provider, diskGiB int) float64 {
	per, free := p.DiskPrice()
	if diskGiB <= free {
		return 0
	}
	return float64(diskGiB-free) * per
}

// Machines Lasagna turns into Lasagna machines (agents run there) carry
// LabelRole; build boxes have none.
const (
	LabelRole   = "lasagna.role"
	RoleMachine = "machine"
)

// Others is a provider that can list the account's machines Lasagna didn't
// make, so one made in the provider's own dashboard can be adopted.
type Others interface {
	// ListOthers is every machine in the account without Label.
	ListOthers(ctx context.Context) ([]Machine, error)
}

// Labeler is a provider that can replace a machine's labels.
type Labeler interface {
	SetLabels(ctx context.Context, id string, labels map[string]string) error
}

// Lifecycle is a provider whose machines stop themselves: after an idle
// time, and at the end of a lifetime counted from their start. Lasagna
// machines set both so the Mac decides when they sleep, with the
// provider's idle stop only a backstop.
type Lifecycle interface {
	// SetLifecycle sets the idle stop (minutes) and restarts the lifetime
	// countdown (seconds).
	SetLifecycle(ctx context.Context, id string, idleMinutes, lifetimeSeconds int) error
}

// ErrUnsupported is an action a provider can't take on its machines (an
// SSH host can't be started, stopped or deleted).
var ErrUnsupported = errors.New("this machine's provider can't do that")

// ErrNotFound is a machine the provider doesn't have.
var ErrNotFound = errors.New("no such machine at the provider")

// APIError is a provider's own answer to a request it refused, shown to
// the person as it is (a size over the plan's limits, a quota, a bad key).
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return e.Message }
