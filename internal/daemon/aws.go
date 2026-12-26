package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
)

// AWS signs in through a profile in ~/.aws, so Lasagna keeps only the
// profile's name, the region and where machines go, in
// <home>/providers/aws.json. Each machine's ssh key is in <home>/ssh/aws.

// awsFiles are the AWS CLI's files; tests point them at a temp folder.
var awsFiles = cloud.DefaultAWSFiles

// newAWS makes the AWS provider from its settings; tests replace it.
var newAWS = func(set api.AWSSettings) cloud.Provider { return awsFromSettings(set) }

func awsFromSettings(set api.AWSSettings) *cloud.AWS {
	return &cloud.AWS{Profile: set.Profile, Region: set.Region, SubnetID: set.SubnetID, AMI: set.AMI, Arch: set.Arch,
		SSM: set.SSM, InstanceProfile: set.InstanceProfile, SSHUser: set.SSHUser, Tags: set.Tags}
}

func (s *Server) awsSettingsPath() string { return filepath.Join(s.StateDir, "providers", "aws.json") }

func (s *Server) awsKeyDir() string { return filepath.Join(s.StateDir, "ssh", "aws") }

func (s *Server) awsSettings() (api.AWSSettings, bool) {
	var set api.AWSSettings
	b, err := os.ReadFile(s.awsSettingsPath())
	if err != nil || json.Unmarshal(b, &set) != nil || set.Profile == "" {
		return api.AWSSettings{}, false
	}
	return set, true
}

func (s *Server) removeAWSSettings() error {
	err := os.Remove(s.awsSettingsPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// awsFor is a client for settings that aren't saved yet (the Add AWS
// steps), with the machine keys' folder.
func (s *Server) awsFor(set api.AWSSettings) (*cloud.AWS, error) {
	if strings.TrimSpace(set.Profile) == "" {
		return nil, badRequest("choose an AWS profile")
	}
	a := awsFromSettings(set)
	a.KeyDir = s.awsKeyDir()
	return a, nil
}

// AWSProfiles lists the profiles in ~/.aws with how each signs in.
func (s *Server) AWSProfiles() ([]api.AWSProfile, error) {
	ps, err := awsFiles().Profiles(time.Now())
	if err != nil {
		return nil, err
	}
	out := []api.AWSProfile{}
	for _, p := range ps {
		out = append(out, apiAWSProfile(p))
	}
	return out, nil
}

func apiAWSProfile(p cloud.AWSProfile) api.AWSProfile {
	ap := api.AWSProfile{Name: p.Name, Kind: p.Kind, Region: p.Region, SSOSession: p.SSOSession, SSORole: p.SSORole,
		SignedIn: p.SignedIn, RoleName: p.RoleName, Through: p.Through}
	if !p.Expires.IsZero() {
		ap.Expires = p.Expires.Unix()
	}
	return ap
}

func (s *Server) awsProfile(name string) (api.AWSProfile, error) {
	ps, err := s.AWSProfiles()
	if err != nil {
		return api.AWSProfile{}, err
	}
	for _, p := range ps {
		if p.Name == name {
			return p, nil
		}
	}
	return api.AWSProfile{}, badRequest("no AWS profile called " + name)
}

// lockedBuffer collects a command's output while it runs.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// awsSignInWait is how long AWSSignIn waits for the CLI's first lines.
var awsSignInWait = 3 * time.Second

// AWSSignIn opens the browser on this Mac through the AWS CLI and
// returns its first lines. The CLI has up to ten minutes to finish, and
// a successful sign-in refreshes the provider check.
func (s *Server) AWSSignIn(name string) (api.AWSSignInStarted, error) {
	p, err := s.awsProfile(name)
	if err != nil {
		return api.AWSSignInStarted{}, err
	}
	if p.Kind != api.AWSKindSSO && p.Kind != api.AWSKindLogin {
		return api.AWSSignInStarted{}, badRequest(name + " doesn't use browser sign-in")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	cmd, err := cloud.AWSSignInCommand(ctx, name, p.Kind)
	if err != nil {
		cancel()
		return api.AWSSignInStarted{}, err
	}
	var out lockedBuffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		cancel()
		return api.AWSSignInStarted{}, err
	}
	done := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		cancel()
		done <- err
		if err == nil {
			s.check(context.Background(), "aws", true)
		}
	}()
	select {
	case err := <-done:
		if err != nil {
			command := strings.Join(cmd.Args[1:len(cmd.Args)-1], " ")
			return api.AWSSignInStarted{}, badRequestf("AWS browser sign-in failed. Run aws %s %q in Terminal to see the AWS CLI error.", command, name)
		}
	case <-time.After(awsSignInWait):
	}
	return api.AWSSignInStarted{Started: true, Output: strings.TrimSpace(out.String())}, nil
}

// AWSSetupSSO writes an SSO profile to ~/.aws/config.
func (s *Server) AWSSetupSSO(req api.AWSSSOSetup) (api.AWSProfile, error) {
	err := awsFiles().SetupSSO(cloud.AWSSSOSetup{Profile: req.Profile, Session: req.Session, StartURL: req.StartURL,
		SSORegion: req.SSORegion, AccountID: req.AccountID, RoleName: req.RoleName, Region: req.Region})
	if err != nil {
		return api.AWSProfile{}, err
	}
	return s.awsProfile(req.Profile)
}

// AWSPasteKeys writes access keys as the lasagna profile in
// ~/.aws/credentials. Lasagna doesn't keep them.
func (s *Server) AWSPasteKeys(req api.AWSKeys) (api.AWSProfile, error) {
	err := awsFiles().PasteKeys(cloud.AWSKeys{AccessKeyID: req.AccessKeyID, SecretAccessKey: req.SecretAccessKey,
		SessionToken: req.SessionToken, Region: req.Region})
	if err != nil {
		return api.AWSProfile{}, err
	}
	return s.awsProfile(cloud.AWSKeysProfile)
}

// AWSCheck says who a profile acts as.
func (s *Server) AWSCheck(ctx context.Context, set api.AWSSettings) (api.AWSIdentity, error) {
	a, err := s.awsFor(set)
	if err != nil {
		return api.AWSIdentity{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	id, err := a.Identity(cctx)
	if err != nil {
		return api.AWSIdentity{}, err
	}
	return api.AWSIdentity{Account: id.Account, Alias: id.Alias, Principal: id.Principal, Region: id.Region}, nil
}

// AWSPermissions runs the permission check for settings.
func (s *Server) AWSPermissions(ctx context.Context, set api.AWSSettings) (api.AWSPermReport, error) {
	a, err := s.awsFor(set)
	if err != nil {
		return api.AWSPermReport{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	rep, err := a.Permissions(cctx)
	if err != nil {
		return api.AWSPermReport{}, err
	}
	out := api.AWSPermReport{Perms: []api.AWSPerm{}, RequiredTags: rep.RequiredTags, UseSSM: rep.UseSSM, Policy: rep.Policy}
	for _, p := range rep.Perms {
		out.Perms = append(out.Perms, api.AWSPerm{ID: p.ID, Title: p.Title, Status: p.Status, Detail: p.Detail})
	}
	return out, nil
}

// AWSNetworks lists the VPCs and subnets a profile sees in its region.
func (s *Server) AWSNetworks(ctx context.Context, set api.AWSSettings) ([]api.AWSVPC, error) {
	a, err := s.awsFor(set)
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	vpcs, err := a.Networks(cctx)
	if err != nil {
		return nil, err
	}
	out := []api.AWSVPC{}
	for _, v := range vpcs {
		av := api.AWSVPC{ID: v.ID, Name: v.Name, CIDR: v.CIDR, Default: v.Default, Subnets: []api.AWSSubnet{}}
		for _, sn := range v.Subnets {
			av.Subnets = append(av.Subnets, api.AWSSubnet{ID: sn.ID, Name: sn.Name, Zone: sn.Zone, CIDR: sn.CIDR, Public: sn.Public, Default: sn.Default})
		}
		out = append(out, av)
	}
	return out, nil
}

// SetAWS checks the profile signs in and, when it does, saves the
// settings as the AWS provider's.
func (s *Server) SetAWS(ctx context.Context, set api.AWSSettings) (api.Provider, error) {
	set.Profile = strings.TrimSpace(set.Profile)
	if set.Profile == "" {
		return api.Provider{}, badRequest("choose an AWS profile")
	}
	if set.Arch != "" && set.Arch != "amd64" && set.Arch != "arm64" {
		return api.Provider{}, badRequest("the architecture is amd64 or arm64")
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	_, err := newAWS(set).Check(cctx)
	cancel()
	if err != nil {
		return api.Provider{}, badRequestf("the profile didn't work: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(s.awsSettingsPath()), 0o700); err != nil {
		return api.Provider{}, err
	}
	if err := writeJSONFile(s.awsSettingsPath(), set); err != nil {
		return api.Provider{}, err
	}
	s.check(ctx, "aws", true)
	s.forgetMachines()
	return s.providerStatus(ctx, "aws"), nil
}

func decodeAWS[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var v T
	return v, decode(w, r, &v)
}

func (s *Server) awsProfilesHandler(w http.ResponseWriter, r *http.Request) {
	ps, err := s.AWSProfiles()
	reply(w, http.StatusOK, ps, err)
}

func (s *Server) awsSignInHandler(w http.ResponseWriter, r *http.Request) {
	if req, ok := decodeAWS[api.AWSSignIn](w, r); ok {
		res, err := s.AWSSignIn(req.Profile)
		reply(w, http.StatusOK, res, err)
	}
}

func (s *Server) awsSSOHandler(w http.ResponseWriter, r *http.Request) {
	if req, ok := decodeAWS[api.AWSSSOSetup](w, r); ok {
		p, err := s.AWSSetupSSO(req)
		reply(w, http.StatusOK, p, err)
	}
}

func (s *Server) awsKeysHandler(w http.ResponseWriter, r *http.Request) {
	if req, ok := decodeAWS[api.AWSKeys](w, r); ok {
		p, err := s.AWSPasteKeys(req)
		req = api.AWSKeys{}
		reply(w, http.StatusOK, p, err)
	}
}

func (s *Server) awsCheckHandler(w http.ResponseWriter, r *http.Request) {
	if req, ok := decodeAWS[api.AWSSettings](w, r); ok {
		id, err := s.AWSCheck(r.Context(), req)
		reply(w, http.StatusOK, id, err)
	}
}

func (s *Server) awsPermsHandler(w http.ResponseWriter, r *http.Request) {
	if req, ok := decodeAWS[api.AWSSettings](w, r); ok {
		rep, err := s.AWSPermissions(r.Context(), req)
		reply(w, http.StatusOK, rep, err)
	}
}

func (s *Server) awsNetworksHandler(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	vpcs, err := s.AWSNetworks(r.Context(), api.AWSSettings{Profile: q.Get("profile"), Region: q.Get("region")})
	reply(w, http.StatusOK, vpcs, err)
}

func (s *Server) awsGetHandler(w http.ResponseWriter, r *http.Request) {
	set, _ := s.awsSettings()
	writeJSON(w, http.StatusOK, set)
}

func (s *Server) awsSetHandler(w http.ResponseWriter, r *http.Request) {
	if req, ok := decodeAWS[api.AWSSettings](w, r); ok {
		p, err := s.SetAWS(r.Context(), req)
		reply(w, http.StatusOK, p, err)
	}
}
