package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
)

const awsUsage = "usage: lasagna aws profiles | check --profile <p> [--region r] | perms --profile <p> [--region r] [--ssm] [--policy]"

// runAWS is `lasagna aws profiles|check|perms`: what the AWS provider's
// setup in Settings > Machines sees, through the daemon, for testing.
func runAWS(args []string) error {
	if len(args) == 0 {
		return errors.New(awsUsage)
	}
	c, err := client.Local()
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("aws "+args[0], flag.ExitOnError)
	profile := fs.String("profile", "", "AWS profile")
	region := fs.String("region", "", "AWS region (the profile's own when empty)")
	ssm := fs.Bool("ssm", false, "reach machines through Session Manager")
	policy := fs.Bool("policy", false, "print the IAM policy Lasagna needs")
	_ = fs.Parse(args[1:])
	set := api.AWSSettings{Profile: *profile, Region: *region, SSM: *ssm}
	switch args[0] {
	case "profiles":
		ps, err := c.AWSProfiles()
		if err != nil {
			return err
		}
		for _, p := range ps {
			fmt.Println(awsProfileLine(p, time.Now()))
		}
		return nil
	case "check":
		id, err := c.AWSCheck(set)
		if err != nil {
			return err
		}
		acct := id.Account
		if id.Alias != "" {
			acct = id.Alias + " (" + id.Account + ")"
		}
		fmt.Printf("account   %s\nsigned in %s\nregion    %s\n", acct, id.Principal, id.Region)
		return nil
	case "perms":
		rep, err := c.AWSPermissions(set)
		if err != nil {
			return err
		}
		mark := map[string]string{api.PermOK: "ok ", api.PermWarn: "!  ", api.PermBlocked: "no "}
		for _, p := range rep.Perms {
			line := mark[p.Status] + p.Title
			if p.Detail != "" {
				line += ": " + p.Detail
			}
			fmt.Println(line)
		}
		if len(rep.RequiredTags) > 0 {
			fmt.Println("required tags:", strings.Join(rep.RequiredTags, ", "))
		}
		if rep.UseSSM {
			fmt.Println("machines will be reached through Session Manager")
		}
		if *policy {
			fmt.Println(rep.Policy)
		}
		return nil
	}
	fmt.Fprintln(os.Stderr, awsUsage)
	os.Exit(2)
	return nil
}

func awsProfileLine(p api.AWSProfile, now time.Time) string {
	parts := []string{p.Kind}
	switch p.Kind {
	case api.AWSKindSSO:
		if p.SSORole != "" {
			parts = append(parts, p.SSORole)
		}
	case api.AWSKindRole:
		r := p.RoleName
		if p.Through != "" {
			r += ", through " + p.Through
		}
		parts = append(parts, r)
	}
	if p.Region != "" {
		parts = append(parts, p.Region)
	}
	if p.Kind == api.AWSKindSSO {
		if p.SignedIn {
			left := time.Unix(p.Expires, 0).Sub(now)
			if left >= time.Hour {
				parts = append(parts, fmt.Sprintf("signed in, %dh left", int(left.Hours())))
			} else {
				parts = append(parts, fmt.Sprintf("signed in, %dm left", int(left.Minutes())))
			}
		} else {
			parts = append(parts, "signed out")
		}
	}
	return fmt.Sprintf("%-24s %s", p.Name, strings.Join(parts, " · "))
}
