import AppKit
import SwiftUI

// Connecting AWS: Lasagna uses a profile from ~/.aws, so keys, SSO, roles
// and credential helpers all work and no AWS secret is kept by Lasagna.
// The screens: which profile (with browser sign-in), setting one up, what
// the account lets it do, and where its machines go.

/// AWS › Which access?: the profiles in ~/.aws and their browser sign-in.
struct AWSProfileList: View {
    let profiles: [AWSProfile]
    @Binding var chosen: String?
    var signingIn: String?
    var signInRequired: Set<String> = []
    var bannerProfile: String?
    let signIn: (String) -> Void
    let setUpSSO: () -> Void
    let pasteKeys: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("From ~/.aws/config. Lasagna uses the profile; it never sees your keys.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
            VStack(spacing: 0) {
                ForEach(profiles) { p in
                    row(p)
                    if p.id != profiles.last?.id { Divider().overlay(Palette.border) }
                }
                if profiles.isEmpty {
                    Text("No profiles in ~/.aws yet. Set up SSO or paste access keys to add one.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted).padding(12)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .surface(Palette.canvas, radius: 10)
            HStack(spacing: 8) {
                Button("Set up SSO…", action: setUpSSO).buttonStyle(LasagnaButton())
                Button("Paste access keys…", action: pasteKeys).buttonStyle(LasagnaButton())
            }
            if let signingIn {
                Text("Complete the AWS sign-in for \(signingIn) in your browser.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private func row(_ p: AWSProfile) -> some View {
        let on = chosen == p.name
        let required = signInRequired.contains(p.name)
        let signedOut = CloudMachineFormat.needsSignIn(p)
        let command = CloudMachineFormat.awsSignInCommand(p)
        return HStack(spacing: 10) {
            Button { chosen = p.name } label: {
                HStack(spacing: 10) {
                    Image(systemName: on ? "largecircle.fill.circle" : "circle")
                        .foregroundStyle(on ? Palette.primary : Palette.muted)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(p.name).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                        Text(CloudMachineFormat.awsLine(p)).font(.ui(size: 12))
                            .foregroundStyle(required || signedOut ? Palette.warning : Palette.muted)
                        if required && !signedOut && bannerProfile != p.name {
                            Text("Sign-in required").font(.ui(size: 12)).foregroundStyle(Palette.warning)
                        }
                    }
                    Spacer(minLength: 0)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            if bannerProfile != p.name && (required || signedOut || p.kind == "login") {
                Button(signingIn == p.name ? "Signing in…" : required ? "Sign in again" : "Sign in") { signIn(p.name) }
                    .buttonStyle(LasagnaButton())
                    .disabled(signingIn != nil)
                    .help(command.map { "Runs \($0), which opens your browser" } ?? "Opens AWS sign-in in your browser")
            }
            TagChip(text: CloudMachineFormat.awsKind(p.kind), color: command == nil ? Palette.muted : Palette.primary)
        }
        .padding(.horizontal, 12).padding(.vertical, 9)
        .background(on ? Palette.primary.opacity(0.07) : .clear)
    }
}

/// Set up SSO…: the start URL and the account and role to sign in as,
/// written as a profile to ~/.aws/config.
struct AWSSSOSheet: View {
    @Environment(AppStore.self) private var store
    var live = true
    let done: (AWSProfile?) -> Void
    @State private var req = AWSSSOSetup(profile: "", startUrl: "", ssoRegion: "us-east-1", accountId: "", roleName: "", region: "us-east-1")
    @State private var asking = false
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Set up AWS SSO").font(.ui(size: 16, weight: .semibold)).foregroundStyle(Palette.text)
            Text("Your company's IAM Identity Center start URL and the account and role to use. Lasagna writes an sso-session and a profile to ~/.aws/config, then you sign in.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
            field("Profile name", $req.profile, "experiments")
            field("Start URL", $req.startUrl, "https://example.awsapps.com/start")
            HStack(spacing: 10) {
                field("SSO region", $req.ssoRegion, "us-east-1")
                field("Machines' region", Binding(get: { req.region ?? "" }, set: { req.region = $0 }), "us-east-1")
            }
            HStack(spacing: 10) {
                field("Account ID", $req.accountId, "123456789012")
                field("Role", $req.roleName, "Admin")
            }
            if let error { ErrorText(error) }
            HStack {
                Button("Cancel") { done(nil) }.buttonStyle(LasagnaButton(kind: .quiet))
                Spacer()
                if asking { ProgressView().controlSize(.small) }
                Button("Add profile") { save() }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .disabled(asking || [req.profile, req.startUrl, req.accountId, req.roleName].contains { $0.trimmingCharacters(in: .whitespaces).isEmpty })
                    .keyboardShortcut(.defaultAction)
            }
        }
        .padding(22)
        .frame(width: 520)
        .background(Palette.card)
    }

    private func save() {
        guard live else { return }
        asking = true
        error = nil
        Task {
            do { done(try await store.client.awsSetupSSO(req)) } catch { self.error = error.localizedDescription }
            asking = false
        }
    }
}

/// Paste access keys…: written as the lasagna profile to
/// ~/.aws/credentials, where the CLI expects keys.
struct AWSKeysSheet: View {
    @Environment(AppStore.self) private var store
    var live = true
    let done: (AWSProfile?) -> Void
    @State private var keyID = ""
    @State private var secret = ""
    @State private var session = ""
    @State private var region = "us-east-1"
    @State private var asking = false
    @State private var error: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Paste AWS access keys").font(.ui(size: 16, weight: .semibold)).foregroundStyle(Palette.text)
            Text("They're written as the lasagna profile to ~/.aws/credentials, readable only by you. Lasagna itself keeps only the profile's name.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                .fixedSize(horizontal: false, vertical: true)
            field("Access key ID", $keyID, "AKIA…")
            VStack(alignment: .leading, spacing: 4) {
                SectionLabel(text: "Secret access key")
                SecureField("", text: $secret, prompt: Text("Secret access key").foregroundStyle(Palette.faint)).lasagnaField()
            }
            VStack(alignment: .leading, spacing: 4) {
                SectionLabel(text: "Session token (only for temporary keys)")
                SecureField("", text: $session, prompt: Text("Optional").foregroundStyle(Palette.faint)).lasagnaField()
            }
            field("Region", $region, "us-east-1")
            if let error { ErrorText(error) }
            HStack {
                Button("Cancel") { done(nil) }.buttonStyle(LasagnaButton(kind: .quiet))
                Spacer()
                if asking { ProgressView().controlSize(.small) }
                Button("Save keys") { save() }
                    .buttonStyle(LasagnaButton(kind: .primary))
                    .disabled(asking || keyID.trimmingCharacters(in: .whitespaces).isEmpty || secret.trimmingCharacters(in: .whitespaces).isEmpty)
                    .keyboardShortcut(.defaultAction)
            }
        }
        .padding(22)
        .frame(width: 480)
        .background(Palette.card)
    }

    private func save() {
        guard live else { return }
        asking = true
        error = nil
        let req = AWSKeys(accessKeyId: keyID.trimmingCharacters(in: .whitespacesAndNewlines),
                          secretAccessKey: secret.trimmingCharacters(in: .whitespacesAndNewlines),
                          sessionToken: session.isEmpty ? nil : session.trimmingCharacters(in: .whitespacesAndNewlines),
                          region: region.isEmpty ? nil : region)
        Task {
            do {
                let p = try await store.client.awsPasteKeys(req)
                secret = ""
                session = ""
                done(p)
            } catch {
                self.error = error.localizedDescription
            }
            asking = false
        }
    }
}

/// A labelled text field for the AWS sheets.
private func field(_ label: String, _ text: Binding<String>, _ prompt: String) -> some View {
    VStack(alignment: .leading, spacing: 4) {
        SectionLabel(text: label)
        TextField("", text: text, prompt: Text(prompt).foregroundStyle(Palette.faint)).lasagnaField()
    }
}

/// AWS › <profile>: the account it reaches, and what it lets Lasagna do,
/// checked with dry runs before anything is made: each action ok, a
/// warning or blocked (with why), the tags the organisation requires with
/// Add them, and the IAM policy to hand an admin.
struct AWSAccountCheck: View {
    let profile: String
    let identity: AWSIdentity?
    let report: AWSPermReport?
    /// Tags already chosen, so a required one shows as added.
    var tags: [String: String] = [:]
    var checking = false
    let addTags: ([String]) -> Void
    var changeRegion: (() -> Void)?

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let id = identity {
                VStack(alignment: .leading, spacing: 6) {
                    fact("Account", (id.alias.map { "\($0) " } ?? "") + "(\(id.account))")
                    fact("Signed in as", id.principal ?? profile)
                    HStack(alignment: .firstTextBaseline, spacing: 10) {
                        Text("Region").foregroundStyle(Palette.muted).frame(width: 110, alignment: .leading)
                        Text(id.region).foregroundStyle(Palette.text)
                        if let changeRegion {
                            Button("change", action: changeRegion).buttonStyle(.plain).foregroundStyle(Palette.primary)
                        }
                    }
                }
                .font(.ui(size: 13))
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .surface(Palette.canvas, radius: 10)
            }
            SectionLabel(text: "What this access can do")
            if checking && report == nil {
                HStack(spacing: 8) {
                    ProgressView().controlSize(.small)
                    Text("Checking with dry runs. Nothing is made or changed.").font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
            }
            if let r = report {
                VStack(spacing: 0) {
                    ForEach(r.perms) { p in
                        permRow(p)
                        Divider().overlay(Palette.border)
                    }
                    tagsRow(r.requiredTags ?? [])
                }
                .surface(Palette.canvas, radius: 10)
                HStack(spacing: 8) {
                    Button("Copy IAM policy") {
                        Pasteboard.copy(r.policy)
                    }
                    .buttonStyle(LasagnaButton())
                    Text("Exactly the actions Lasagna uses, for an admin to grant.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
            }
        }
    }

    private func fact(_ k: String, _ v: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Text(k).foregroundStyle(Palette.muted).frame(width: 110, alignment: .leading)
            Text(v).foregroundStyle(Palette.text).textSelection(.enabled)
            Spacer(minLength: 0)
        }
    }

    private func permRow(_ p: AWSPerm) -> some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: p.status == PermStatus.ok ? "checkmark.circle.fill"
                  : p.status == PermStatus.warn ? "exclamationmark.circle.fill" : "xmark.octagon.fill")
                .foregroundStyle(p.status == PermStatus.ok ? Palette.success : p.status == PermStatus.warn ? Palette.warning : Palette.danger)
            VStack(alignment: .leading, spacing: 2) {
                Text(p.title).font(.ui(size: 13)).foregroundStyle(Palette.text)
                if let d = p.detail, !d.isEmpty {
                    Text(d).font(.ui(size: 12)).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
                }
            }
            Spacer(minLength: 8)
            if p.status != PermStatus.ok {
                TagChip(text: p.status == PermStatus.warn ? "warning" : "blocked",
                        color: p.status == PermStatus.warn ? Palette.warning : Palette.danger)
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 9)
    }

    @ViewBuilder private func tagsRow(_ required: [String]) -> some View {
        let missing = required.filter { (tags[$0] ?? "").isEmpty }
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: required.isEmpty ? "checkmark.circle.fill" : missing.isEmpty ? "checkmark.circle.fill" : "exclamationmark.circle.fill")
                .foregroundStyle(missing.isEmpty ? Palette.success : Palette.warning)
            VStack(alignment: .leading, spacing: 2) {
                Text(required.isEmpty ? "Tag what it makes" : "Required tags: " + required.joined(separator: ", "))
                    .font(.ui(size: 13)).foregroundStyle(Palette.text)
                Text(required.isEmpty ? "Everything is tagged lasagna=1, so its rules can be limited to Lasagna's machines."
                     : missing.isEmpty ? "Every machine will carry them." : "Your organisation wants every instance to carry them.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted)
            }
            Spacer(minLength: 8)
            if !missing.isEmpty {
                Button("Add them") { addTags(missing) }.buttonStyle(LasagnaButton())
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 9)
    }
}

/// AWS › Where it lives: network, size, image and tags. Only what a company
/// commonly locks down; everything else is Lasagna's default.
struct AWSWhereStep: View {
    let vpcs: [AWSVPC]
    @Binding var settings: AWSSettings
    @Binding var vcpu: Int
    @Binding var memoryGib: Int
    let provider: Provider?
    var requiredTags: [String] = []
    @State private var pickSubnet = false
    @State private var newTagKey = ""

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            VStack(alignment: .leading, spacing: 6) {
                SectionLabel(text: "Network")
                choice(on: settings.subnetId == nil && !pickSubnet, title: "Default VPC, public subnet",
                       detail: "Simplest. Personal accounts usually have this.") {
                    pickSubnet = false
                    settings.subnetId = nil
                }
                choice(on: settings.subnetId != nil || pickSubnet, title: "Pick a VPC and subnet",
                       detail: "For accounts that only allow private subnets. Session Manager still reaches it.") {
                    pickSubnet = true
                }
                if settings.subnetId != nil || pickSubnet {
                    Picker("", selection: Binding(get: { settings.subnetId ?? "" }, set: { settings.subnetId = $0.isEmpty ? nil : $0 })) {
                        Text("Choose a subnet").tag("")
                        ForEach(vpcs) { v in
                            ForEach(v.subnets) { s in
                                Text("\(v.name ?? v.id) · \(s.name ?? s.id) · \(s.zone)\(s.public == true ? " · public" : " · private")").tag(s.id)
                            }
                        }
                    }
                    .labelsHidden()
                    .padding(.leading, 26)
                    Toggle("Reach it through Session Manager (no open port)", isOn: Binding(get: { settings.ssm ?? false }, set: { settings.ssm = $0 }))
                        .toggleStyle(.checkbox).font(.ui(size: 12)).padding(.leading, 26)
                }
            }
            VStack(alignment: .leading, spacing: 6) {
                BoxSizePicker(vcpu: $vcpu, memoryGib: $memoryGib, provider: provider, diskGib: 0, aws: true)
            }
            VStack(alignment: .leading, spacing: 6) {
                SectionLabel(text: "Image")
                HStack(spacing: 8) {
                    Chip(title: "Debian 13 (latest, from AWS)", on: (settings.ami ?? "").isEmpty) { settings.ami = nil }
                    TextField("", text: Binding(get: { settings.ami ?? "" }, set: { settings.ami = $0.isEmpty ? nil : $0 }),
                              prompt: Text("or your company's AMI (ami-…)").foregroundStyle(Palette.faint))
                        .lasagnaField()
                }
            }
            VStack(alignment: .leading, spacing: 6) {
                SectionLabel(text: "Tags")
                FlowTags(tags: settings.tags ?? [:], required: requiredTags) { k, v in
                    var t = settings.tags ?? [:]
                    t[k] = v
                    settings.tags = t
                } remove: { k in
                    settings.tags?[k] = nil
                }
                HStack(spacing: 8) {
                    TextField("", text: $newTagKey, prompt: Text("Add a tag").foregroundStyle(Palette.faint)).lasagnaField().frame(width: 180)
                    Button("Add") {
                        let k = newTagKey.trimmingCharacters(in: .whitespaces)
                        guard !k.isEmpty else { return }
                        var t = settings.tags ?? [:]
                        t[k] = t[k] ?? ""
                        settings.tags = t
                        newTagKey = ""
                    }
                    .buttonStyle(LasagnaButton())
                    Text("lasagna=1 is always added.").font(.ui(size: 12)).foregroundStyle(Palette.faint)
                }
            }
        }
    }

    private func choice(on: Bool, title: String, detail: String, pick: @escaping () -> Void) -> some View {
        Button(action: pick) {
            HStack(alignment: .top, spacing: 10) {
                Image(systemName: on ? "largecircle.fill.circle" : "circle").foregroundStyle(on ? Palette.primary : Palette.muted)
                VStack(alignment: .leading, spacing: 2) {
                    Text(title).font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text)
                    Text(detail).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
                Spacer()
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}

/// Tags as editable key: value pairs, required ones marked.
struct FlowTags: View {
    let tags: [String: String]
    var required: [String] = []
    let set: (String, String) -> Void
    let remove: (String) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            ForEach(tags.keys.sorted(), id: \.self) { k in
                HStack(spacing: 8) {
                    Text(k + ":").font(.ui(size: 13, weight: .medium)).foregroundStyle(Palette.text).frame(width: 110, alignment: .leading)
                    TextField("", text: Binding(get: { tags[k] ?? "" }, set: { set(k, $0) }),
                              prompt: Text("value").foregroundStyle(Palette.faint))
                        .lasagnaField()
                    if required.contains(k) {
                        TagChip(text: "required", color: (tags[k] ?? "").isEmpty ? Palette.warning : Palette.muted)
                    } else {
                        Button { remove(k) } label: { Image(systemName: "xmark") }.buttonStyle(.plain).foregroundStyle(Palette.muted)
                    }
                }
            }
        }
    }
}

/// EC2 sizes and prices as Lasagna's daemon picks them: the cheapest t3 or
/// m7i that fits, us-east-1 on-demand estimates.
enum AWSFormat {
    static let table: [(name: String, vcpu: Int, mem: Int, price: Double)] = [
        ("t3.micro", 2, 1, 0.0104), ("t3.small", 2, 2, 0.0208), ("t3.medium", 2, 4, 0.0416), ("t3.large", 2, 8, 0.0832),
        ("t3.xlarge", 4, 16, 0.1664), ("t3.2xlarge", 8, 32, 0.3328),
        ("m7i.4xlarge", 16, 64, 0.8064), ("m7i.8xlarge", 32, 128, 1.6128),
        ("m7i.12xlarge", 48, 192, 2.4192), ("m7i.16xlarge", 64, 256, 3.2256),
    ]

    static func pick(vcpu: Int, memoryGib: Int) -> (name: String, vcpu: Int, mem: Int, price: Double)? {
        table.first { $0.vcpu >= vcpu && $0.mem >= memoryGib }
    }

    /// "t3.xlarge · 4 vCPU · 16 GiB".
    static func instanceType(vcpu: Int, memoryGib: Int) -> String {
        guard let t = pick(vcpu: vcpu, memoryGib: memoryGib) else {
            return "\(vcpu) vCPU · \(memoryGib) GiB"
        }
        return "\(t.name) · \(t.vcpu) vCPU · \(t.mem) GiB"
    }

    static func price(vcpu: Int, memoryGib: Int) -> Double? { pick(vcpu: vcpu, memoryGib: memoryGib)?.price }
}

// MARK: - SSH hosts

/// A box you can SSH to: the hosts in ~/.ssh/config, whether each answers,
/// and which is already a machine.
struct SSHHostPicker: View {
    let hosts: [SSHHostOption]
    @Binding var chosen: String?
    var loading = false

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text("Hosts from ~/.ssh/config. Your bastions and proxies keep working.")
                .font(.ui(size: 12)).foregroundStyle(Palette.muted)
            if loading && hosts.isEmpty {
                HStack(spacing: 8) { ProgressView().controlSize(.small); Text("Reading ~/.ssh/config…").foregroundStyle(Palette.muted) }
                    .font(.ui(size: 13))
            }
            VStack(spacing: 0) {
                ForEach(hosts) { h in
                    row(h)
                    if h.id != hosts.last?.id { Divider().overlay(Palette.border) }
                }
                if hosts.isEmpty && !loading {
                    Text("No hosts in ~/.ssh/config. Add one there, then look again.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.muted).padding(12)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .surface(Palette.canvas, radius: 10)
            Text("Lasagna can't start, stop or resize these, so it never sleeps them. Everything from Install onwards is the same.")
                .font(.ui(size: 12)).foregroundStyle(Palette.faint)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func row(_ h: SSHHostOption) -> some View {
        let on = chosen == h.alias
        let usable = h.added != true && h.reachable != false
        return Button { if usable { chosen = h.alias } } label: {
            HStack(spacing: 10) {
                Image(systemName: on ? "largecircle.fill.circle" : "circle")
                    .foregroundStyle(on ? Palette.primary : usable ? Palette.muted : Palette.faint)
                VStack(alignment: .leading, spacing: 2) {
                    Text(h.alias).font(.ui(size: 13, weight: .medium)).foregroundStyle(usable ? Palette.text : Palette.muted)
                    Text(CloudMachineFormat.sshLine(h)).font(.ui(size: 12)).foregroundStyle(Palette.muted)
                }
                Spacer()
                if h.added == true {
                    TagChip(text: "already a machine")
                } else if let r = h.reachable {
                    TagChip(text: r ? "reachable" : "offline", color: r ? Palette.success : Palette.faint)
                } else {
                    TagChip(text: "through a proxy")
                }
            }
            .padding(.horizontal, 12).padding(.vertical, 9)
            .background(on ? Palette.primary.opacity(0.07) : .clear)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(h.reachable == false ? "Nothing answered on port \(h.port) just now" : "")
    }
}

/// The key a chosen SSH host shows: its fingerprint to check against the
/// host's own, and a box to tick once it matches. Lasagna pins the key and
/// won't connect if the host later shows another.
struct SSHHostKeyCheck: View {
    let key: SSHHostKey?
    var loading = false
    var error: String?
    @Binding var confirmed: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            SectionLabel(text: "Host key")
            if loading {
                HStack(spacing: 8) { ProgressView().controlSize(.small); Text("Asking the host for its key…").foregroundStyle(Palette.muted) }
                    .font(.ui(size: 12))
            } else if let key {
                Text("\(key.type)  \(key.fingerprint)")
                    .font(.system(size: 12, design: .monospaced)).foregroundStyle(Palette.text).textSelection(.enabled)
                if key.changed == true {
                    Text("This isn't the key Lasagna pinned for this host before: its identity changed. Only go on if you know why.")
                        .font(.ui(size: 12)).foregroundStyle(Palette.danger).fixedSize(horizontal: false, vertical: true)
                }
                Text("Check it on the host with ssh-keygen -lf /etc/ssh/ssh_host_\(Self.keyFile(key.type))_key.pub.")
                    .font(.ui(size: 12)).foregroundStyle(Palette.muted).textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                Toggle("This is the host's key", isOn: $confirmed)
                    .toggleStyle(.checkbox).font(.ui(size: 12))
            } else if let error {
                Text(error).font(.ui(size: 12)).foregroundStyle(Palette.danger).fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    /// The host key file's name part for a key type (ssh-ed25519 is ed25519).
    static func keyFile(_ type: String) -> String {
        if type.contains("ed25519") { return "ed25519" }
        if type.contains("ecdsa") { return "ecdsa" }
        return "rsa"
    }
}

// MARK: - Settings › Machines › AWS

/// The AWS provider's page: which profile Lasagna uses, its account and
/// what it can do, and changing the profile.
struct AWSProviderPanel: View {
    @Environment(AppStore.self) private var store
    let provider: Provider
    var live = true
    var preview: NewMachinePreview?
    @State private var profiles: [AWSProfile] = []
    @State private var chosen: String?
    @State private var identity: AWSIdentity?
    @State private var report: AWSPermReport?
    @State private var settings = AWSSettings(profile: "")
    @State private var signingIn: String?
    @State private var failedSignInProfile: String?
    @State private var sheet: NewMachineWizard.AWSSheet?
    @State private var action = ActionState()

    private var signInRequired: Set<String> {
        Set([failedSignInProfile, provider.needsSignIn == true ? provider.profile : nil].compactMap { $0 })
    }

    private var bannerProfile: String? {
        provider.profile.flatMap { signInRequired.contains($0) ? $0 : nil }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            VStack(alignment: .leading, spacing: 6) {
                Text(provider.title)
                    .font(.ui(size: 24, weight: .bold)).foregroundStyle(Palette.text)
                    .accessibilityAddTraits(.isHeader)
                Text("Lasagna makes AWS machines as EC2 instances in your own account, through a profile on this Mac. It never stores an AWS secret.")
                    .font(.ui(size: 13)).foregroundStyle(Palette.muted)
                    .fixedSize(horizontal: false, vertical: true)
            }
            VStack(alignment: .leading, spacing: 14) {
                if let p = bannerProfile {
                    HStack(spacing: 8) {
                        Image(systemName: "exclamationmark.circle.fill").foregroundStyle(Palette.warning)
                        Text("The sign-in for \(p) ran out. Sleeping machines can't wake until you sign in again.")
                            .font(.ui(size: 12)).foregroundStyle(Palette.text2)
                        Spacer()
                        Button(signingIn == p ? "Signing in…" : "Sign in again") { signIn(p) }
                            .buttonStyle(LasagnaButton(kind: .primary))
                            .disabled(signingIn != nil)
                    }
                    .padding(10)
                    .surface(Palette.canvas, radius: 10)
                }
                SectionLabel(text: "Which access")
                AWSProfileList(profiles: profiles, chosen: $chosen, signingIn: signingIn,
                               signInRequired: signInRequired, bannerProfile: bannerProfile,
                               signIn: signIn, setUpSSO: { sheet = .sso }, pasteKeys: { sheet = .keys })
                HStack(spacing: 8) {
                    Button(provider.profile == chosen && provider.configured ? "Check again" : "Use \(chosen ?? "this profile")") { use() }
                        .buttonStyle(LasagnaButton(kind: .primary))
                        .disabled(chosen == nil || action.busy || (signingIn != nil && signingIn == chosen))
                    if action.busy { ProgressView().controlSize(.small) }
                }
                if identity != nil || report != nil {
                    AWSAccountCheck(profile: chosen ?? "", identity: identity, report: report, tags: settings.tags ?? [:],
                                    checking: action.busy) { keys in
                        var t = settings.tags ?? [:]
                        for k in keys where t[k] == nil { t[k] = "" }
                        settings.tags = t
                        save()
                    }
                }
                if let error = action.error {
                    ErrorText(error)
                }
            }
            .padding(14)
            .frame(maxWidth: .infinity, alignment: .leading)
            .surface(Palette.card, radius: 12)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .task(id: signingIn) { await waitForSignIn() }
        .task {
            if let p = preview {
                profiles = p.profiles
                identity = p.identity
                report = p.perms
                chosen = provider.profile
                return
            }
            guard live else { return }
            if let p = try? await store.client.awsProfiles() { profiles = p }
            if let s = try? await store.client.awsSettings(), !s.profile.isEmpty {
                settings = s
                chosen = s.profile
            }
        }
        .sheet(item: $sheet) { s in
            Group {
                switch s {
                case .sso: AWSSSOSheet(live: live) { p in took(p) }
                case .keys: AWSKeysSheet(live: live) { p in took(p) }
                }
            }
            .environment(store)
        }
    }

    private func took(_ p: AWSProfile?) {
        sheet = nil
        guard let p else { return }
        profiles.removeAll { $0.name == p.name }
        profiles.append(p)
        chosen = p.name
    }

    private func signIn(_ profile: String) {
        guard live, signingIn == nil else { return }
        action.error = nil
        signingIn = profile
    }

    /// Waits for the browser sign-in that signIn started. It's the task of
    /// signingIn, so it stops when the panel goes away.
    private func waitForSignIn() async {
        guard let profile = signingIn else { return }
        do {
            try await store.client.awsSignIn(profile: profile) { profiles = $0 }
            if failedSignInProfile == profile { failedSignInProfile = nil }
            await store.refreshProviderAfterAWSSignIn(profile)
        } catch {
            if Task.isCancelled { return }
            action.error = error.localizedDescription
        }
        signingIn = nil
    }

    /// Checks the chosen profile, then keeps it as AWS's.
    private func use() {
        guard live, let chosen else { return }
        if settings.profile != chosen { settings = AWSSettings(profile: chosen) }
        action.run {
            do {
                identity = try await store.client.awsCheck(settings)
                report = try await store.client.awsPermissions(settings)
                _ = try await store.client.setAWS(settings)
                if failedSignInProfile == chosen { failedSignInProfile = nil }
                await store.refreshProviders()
            } catch where AWSSignInError.requiresSignIn(error) {
                failedSignInProfile = chosen
                identity = nil
                report = nil
            }
        }
    }

    private func save() {
        guard live else { return }
        let submitted = settings
        Task {
            do {
                _ = try await store.client.setAWS(submitted)
            } catch where AWSSignInError.requiresSignIn(error) {
                failedSignInProfile = submitted.profile
            } catch {
                action.error = error.localizedDescription
            }
        }
    }
}
