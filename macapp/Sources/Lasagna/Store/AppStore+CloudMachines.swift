import Foundation

extension AppStore {
    /// The CLI can write credentials just before the daemon refreshes the saved provider check.
    func refreshProviderAfterAWSSignIn(_ profile: String) async {
        for attempt in 0..<5 {
            if attempt > 0 {
                do { try await Task.sleep(for: .seconds(2)) } catch { return }
            }
            await refreshProviders()
            guard providers.contains(where: { $0.name == "aws" && $0.profile == profile && $0.needsSignIn == true }) else { return }
        }
    }

    /// The cloud Lasagna machine a joined machine is, by name.
    func cloudMachine(named name: String?) -> CloudBox? {
        guard let name, !name.isEmpty else { return nil }
        return machines.first { $0.name == name && $0.isCloudMachine }?.cloud
    }

    /// The cloud machine a work runs on, asleep: sending it something or
    /// opening it wakes it.
    func asleepMachine(for work: Work) -> CloudBox? {
        guard work.isRemote, let box = cloudMachine(named: work.node), box.isAsleep || work.isOffline else { return nil }
        return box
    }

    func isWaking(_ work: Work) -> Bool { work.node.map { wakingMachines.contains($0) } ?? false }

    /// A message or open on a work whose machine sleeps wakes it at the
    /// daemon; this shows it waking until the machine is back.
    func noteWaking(for id: String) {
        guard let w = work(id), let name = w.node, asleepMachine(for: w) != nil, !wakingMachines.contains(name) else { return }
        wakingMachines.insert(name)
        Task { await watchWake(name) }
    }

    /// Looks at the machines every few seconds until one being woken is
    /// back, or five minutes pass.
    private func watchWake(_ name: String) async {
        for _ in 0..<60 {
            try? await Task.sleep(for: .seconds(5))
            await refreshMachines()
            if !wakingMachines.contains(name) { break }
        }
        wakingMachines.remove(name)
    }

    /// Wakes a sleeping cloud machine from its page or a work.
    func wake(_ box: CloudBox, name: String) {
        wakingMachines.insert(name)
        Task {
            do {
                _ = try await client.wakeMachine(box.provider, box.id)
            } catch {
                self.error = error.localizedDescription
            }
            await refreshMachines()
            wakingMachines.remove(name)
        }
    }
}
