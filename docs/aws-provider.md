# AWS as a cloud provider

Lasagna can make its cloud machines as EC2 instances in the person's own AWS account. This page is for the app's Settings > Machines > Add AWS screens: what the daemon offers, and what each call does.

## How it signs in

Lasagna signs in through a profile in `~/.aws/config` and `~/.aws/credentials` (or `AWS_CONFIG_FILE` and `AWS_SHARED_CREDENTIALS_FILE`). The AWS SDK's own credential chain handles every kind: access keys, SSO, an assumed role, or a helper such as aws-vault or Granted (`credential_process`).

- Only the SDK's config, credentials and STS packages are used. EC2, IAM and SSM calls go through a small client in `internal/cloud/awsapi.go` (Query API and SSM's JSON, signed with SigV4 from the loaded credentials), because the SDK's service clients would add over 20 MB to every download.
- Lasagna saves only the profile's name, the region and where machines go, in `~/.lasagna/providers/aws.json`. It never stores an AWS secret.
- "Paste access keys" writes a `lasagna` profile to `~/.aws/credentials`, where the CLI expects keys.
- "Set up SSO" adds an `sso-session` block and a profile using it to `~/.aws/config`. It won't overwrite one that's there.
- "Sign in" runs `aws sso login --profile <name>`, which opens the browser on the Mac.
- When an SSO sign-in runs out, calls fail with "sign in to <profile>", and `GET /providers` sets `needs_sign_in` on AWS. The app shows Sign in.

## What a machine is

- An EC2 instance on the latest Debian 13, from the public SSM parameter `/aws/service/debian/release/13/latest/{amd64,arm64}`, or the image the person names. The login is `admin`.
- Its type is the cheapest from a small built-in table that fits the vCPUs and memory asked for: t3 and m7i (amd64), t4g and m7g (arm64). Prices are us-east-1 on-demand estimates and vary by region.
- It goes in a default subnet of the default VPC, or a chosen subnet.
- It gets a key pair of its own. The private half stays on the Mac in `~/.lasagna/ssh/aws`, mode 0600.
- It also gets a security group of its own that lets in port 22 from the Mac's public IP only. The rule is updated to the Mac's current IP on every start and every new ssh login.
- With Session Manager, there's no security group and no open port. ssh goes through `aws ssm start-session` as a ProxyCommand. The instance needs an instance profile with `AmazonSSMManagedInstanceCore`, and the Mac needs the session-manager-plugin. Debian's image has no SSM agent, so the first boot installs it; a private subnet needs a NAT or VPC endpoints for that.
- Everything is tagged `lasagna=1`, `lasagna.name=<name>` and `Name=<name>`, plus any tags the person adds (for example a company's required `cost-center` and `owner`).
- Delete terminates the instance and removes its key pair, its private key and, once the instance is gone, its security group.
- EC2 has no idle stop. The daemon's own idle rule stops machines; `KeepAlive` does nothing.
- EC2's sshd allows `ssh -R`, so `SSHLogin.ReverseForward` is true.

## API

All calls need the daemon's bearer token, as the rest of the API does.

| Call | Body or query | Answer |
| --- | --- | --- |
| `GET /providers` | | AWS is listed with `source: "profile"`, `profile`, `region`, `account`, `needs_sign_in` |
| `GET /providers/aws/profiles` | | `[]AWSProfile`: name, kind (`sso`, `keys`, `role`, `process`, `unknown`), region, SSO role and signed-in state with expiry, or a role's name and the profile it goes through |
| `POST /providers/aws/signin` | `{profile}` | `{started, output}`: starts `aws sso login`; `output` is its first lines, with the URL and code to use if no browser opens |
| `POST /providers/aws/sso` | `{profile, session?, start_url, sso_region, account_id, role_name, region?}` | the new `AWSProfile` |
| `POST /providers/aws/keys` | `{access_key_id, secret_access_key, session_token?, region?}` | the `lasagna` `AWSProfile`; the keys are never sent back |
| `POST /providers/aws/check` | `AWSSettings` | `{account, alias, principal, region}`; the account ID is shortened (`1234…7890`) |
| `POST /providers/aws/perms` | `AWSSettings` | `{perms: [{id, title, status, detail}], required_tags, use_ssm, policy}` |
| `GET /providers/aws/networks` | `?profile=&region=` | `[]AWSVPC`, each with its subnets (zone, CIDR, `public`, `default`) |
| `PUT /providers/aws` | `AWSSettings` | the AWS `Provider`, once the profile signs in |
| `GET /providers/aws` | | the saved `AWSSettings` |
| `DELETE /providers/aws` | | forgets the settings (machines stay at AWS) |

`AWSSettings` is `{profile, region?, subnet_id?, ami?, arch?, ssm?, instance_profile?, ssh_user?, tags?}`.

After that, AWS machines go through the same calls as Daytona's: `POST /machines/new` with `provider: "aws"`, and start, stop, delete and setup under `/machines/cloud/aws/{instance id}`.

The client has a method for each call (`AWSProfiles`, `AWSSignIn`, `AWSSetupSSO`, `AWSPasteKeys`, `AWSCheck`, `AWSPermissions`, `AWSNetworks`, `SetAWS`, `AWSSettings`). For trying it out there is `lasagna aws profiles|check|perms --profile <p> [--region r] [--ssm] [--policy]`.

## The permission check

The check makes nothing and changes nothing. Where EC2 has a DryRun flag it uses it:

- RunInstances with Lasagna's tags
- ImportKeyPair
- CreateSecurityGroup
- AuthorizeSecurityGroupIngress, on the VPC's default group

EC2 checks that an instance exists before it checks permissions. So Start, Stop and Terminate are dry-run on a Lasagna machine when there is one. Otherwise IAM's policy simulator answers for the profile's own policies; it can't see an organisation's SCPs.

Session Manager counts as ready when three things hold:

- the profile may call ssm DescribeInstanceInformation
- an instance profile is there and can be passed (a RunInstances dry run with it checks `iam:PassRole`)
- the session-manager-plugin is installed on the Mac

When launching is refused, Lasagna looks for the tags it asks for. It reads them from a tag policy's message, or from the decoded authorization message (`sts:DecodeAuthorizationMessage`). Those come back as `required_tags`.

`policy` is an IAM policy listing exactly the actions Lasagna uses, for an admin to grant. Start, stop, delete and the security group rules are limited to resources tagged `lasagna=1`.

## Testing against a real account

```sh
LASAGNA_AWS_E2E_PROFILE=<profile> go test -tags awse2e -run TestAWSE2E -v -timeout 40m ./internal/cloud
```

The test makes one t3.small tagged `purpose=lasagna-test`. It runs:

1. check and the permission check
2. create, then a command over ssh, then `ssh -R` back to the Mac
3. stop, then start; the ssh rule moves back to the Mac's IP
4. delete

Then it checks that no instance, security group, key pair or volume with that tag is left. It removes anything so tagged when it ends, pass or fail.
