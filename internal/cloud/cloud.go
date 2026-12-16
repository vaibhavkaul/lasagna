// Package cloud makes machines at cloud providers for builds: Lasagna's
// agents stay on the person's Mac, and only commands run on these. A
// provider makes, starts, stops and deletes them, and runs a command on
// one (for the first-boot install now, and builds later).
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
	// has one of its own (AWS); empty uses the login's token.
	IdentityFile string
	// ProxyCommand is ssh's ProxyCommand, when the machine is reached
	// through one (AWS Session Manager).
	ProxyCommand string
	// ReverseForward says the host's sshd allows ssh -R (Daytona's
	// gateway doesn't).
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

// ErrNotFound is a machine the provider doesn't have.
var ErrNotFound = errors.New("no such machine at the provider")

// APIError is a provider's own answer to a request it refused, shown to
// the person as it is (a size over the plan's limits, a quota, a bad key).
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return e.Message }
