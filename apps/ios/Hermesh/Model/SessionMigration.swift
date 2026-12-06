import Foundation
import HermeshProto
import HermeshSessions
import SwiftUI

enum SessionDropHighlight: Equatable {
    case rowSlot(sectionID: String, rowID: String, after: Bool)
    case pinHeader
    case machineSection(machineID: String, allowed: Bool)
    case machinePill(machineID: String, allowed: Bool)
}

struct SessionMigrationJob: Equatable {
    enum Phase: String, Equatable {
        case waiting
        case preparing
        case transferring
        case restoring
        case finalizing
        case completed
        case cancelled
        case failed

        var isActive: Bool {
            switch self {
            case .waiting, .preparing, .transferring, .restoring, .finalizing: true
            case .completed, .cancelled, .failed: false
            }
        }
    }

    var migrationID: String
    var sourceSessionID: String
    var targetMachineID: String
    var targetMachineName: String
    var targetProjectID: String = ""
    var targetModel: Hermesh_Session_V1_ModelSelection?
    var runningPolicy: Hermesh_Local_V1_MigrationRunningPolicy = .unspecified
    var excludePaths: [String] = []
    var allowLargeTransfer = false
    var queuedPrompt = ""
    var phase: Phase = .preparing
    var bytesTransferred: UInt64 = 0
    var bytesTotal: UInt64 = 1
    var newSessionID = ""
    var error = ""
    var decision: Hermesh_Local_V1_MigrationDecision?
}

struct StartSessionMigrationParams {
    var session: Session
    var targetMachineID: String
    var targetProjectID: String = ""
    var targetModel: Hermesh_Session_V1_ModelSelection?
    var runningPolicy: Hermesh_Local_V1_MigrationRunningPolicy = .unspecified
    var excludePaths: [String] = []
    var allowLargeTransfer = false
    var queuedPrompt = ""
}

extension AppModel {
    func preflightMigration(_ session: Session, to targetMachineID: String) -> MigrationPreflight {
        let src = machines.first { $0.machineID == session.machineID }
        let dst = machines.first { $0.machineID == targetMachineID }
        return evaluateMigrationTarget(session, targetMachine: dst, sourceMachine: src, projects: projects)
    }

    func migrationBlockedMessage(_ reason: MigrationBlockReason, targetName: String) -> String {
        switch reason {
        case .targetOffline, .sourceOffline, .targetPaused:
            String(localized: "“\(targetName)” is offline")
        case .projectMissing:
            String(localized: "“\(targetName)” doesn’t have this project")
        case .noReadyAgent:
            String(localized: "No available agent on “\(targetName)”")
        case .herUnsupported:
            String(localized: "Her conversations can’t be moved yet")
        case .scratchUnsupported:
            String(localized: "Sessions without a project can’t be moved yet")
        case .sourceArchived:
            String(localized: "Unarchive the session to move it")
        case .targetOutdated, .targetNoGit:
            String(localized: "Update Hermesh on “\(targetName)” to move tasks")
        case .targetDiskLow:
            String(localized: "Not enough free space on “\(targetName)”")
        }
    }

    func migrationShortReason(_ preflight: MigrationPreflight) -> String? {
        guard case .blocked(let reason) = preflight else { return nil }
        return switch reason {
        case .projectMissing: String(localized: "No project")
        case .noReadyAgent: String(localized: "No agent")
        case .targetDiskLow: String(localized: "Low disk")
        case .targetOutdated, .targetNoGit: String(localized: "Needs update")
        case .targetPaused: String(localized: "Paused")
        case .scratchUnsupported: String(localized: "Requires project")
        case .sourceOffline, .targetOffline: String(localized: "Offline")
        case .herUnsupported, .sourceArchived: nil
        }
    }

    func requestMigrateSession(_ session: Session, to targetMachineID: String) {
        let pre = preflightMigration(session, to: targetMachineID)
        if pre == .same { return }
        let targetName = machineName(targetMachineID)
        if case .blocked(let reason) = pre {
            Haptic.warning.play()
            show(migrationBlockedMessage(reason, targetName: targetName))
            return
        }
        Haptic.armed.play()
        // Clear any stale decision from an earlier attempt when opening a fresh confirmation sheet.
        if var existing = migrations[session.sessionID], !existing.phase.isActive {
            existing.decision = nil
            migrations[session.sessionID] = existing
        }
        sheet = .migrateSession(session.sessionID, targetMachineID)
    }

    func startSessionMigration(_ params: StartSessionMigrationParams) {
        guard let api else { return }
        let srcID = params.session.sessionID
        let targetName = machineName(params.targetMachineID)
        migrationClearTasks.removeValue(forKey: srcID)?.cancel()
        migrationTasks.removeValue(forKey: srcID)?.cancel()

        collapsed.remove("machine:\(params.targetMachineID)")

        let localJobID = "local-\(UUID().uuidString.prefix(8))"
        let initialPhase: SessionMigrationJob.Phase = params.runningPolicy == .waitTurnEnd ? .waiting : .preparing
        migrations[srcID] = SessionMigrationJob(
            migrationID: localJobID,
            sourceSessionID: srcID,
            targetMachineID: params.targetMachineID,
            targetMachineName: targetName,
            targetProjectID: params.targetProjectID,
            targetModel: params.targetModel,
            runningPolicy: params.runningPolicy,
            excludePaths: params.excludePaths,
            allowLargeTransfer: params.allowLargeTransfer,
            queuedPrompt: params.queuedPrompt,
            phase: initialPhase
        )

        var req = Hermesh_Local_V1_MigrateSessionRequest()
        req.sourceSessionID = srcID
        req.targetMachineID = params.targetMachineID
        req.targetProjectID = params.targetProjectID
        if let m = params.targetModel { req.targetModel = m }
        req.runningPolicy = params.runningPolicy
        req.excludePaths = params.excludePaths
        req.allowLargeTransfer = params.allowLargeTransfer
        req.mobileInitiator = true
        req.queuedPrompt = params.queuedPrompt

        let task = Task { @MainActor [weak self] in
            guard let self else { return }
            do {
                for try await prog in api.migrateSession(req) {
                    guard !Task.isCancelled else { return }
                    if !prog.migrationID.isEmpty {
                        self.migrations[srcID]?.migrationID = prog.migrationID
                    }
                    switch prog.phase {
                    case .needsDecision:
                        if var cur = self.migrations[srcID] {
                            cur.decision = prog.hasDecision ? prog.decision : nil
                            cur.phase = .cancelled
                            self.migrations[srcID] = cur
                        }
                        self.sheet = .migrateSession(srcID, params.targetMachineID)
                        return
                    case .completed:
                        let newID = prog.newSessionID
                        if var cur = self.migrations[srcID] {
                            cur.phase = .completed
                            cur.newSessionID = newID
                            cur.bytesTransferred = max(prog.bytesTransferred, cur.bytesTransferred)
                            cur.bytesTotal = max(prog.bytesTotal, 1)
                            self.migrations[srcID] = cur
                        }
                        Haptic.success.play()
                        if !prog.warning.isEmpty {
                            self.show(prog.warning)
                        } else {
                            self.show(String(localized: "Continued on “\(targetName)”"))
                        }
                        if !newID.isEmpty {
                            self.openMigratedSession(from: srcID, to: newID)
                        }
                        self.scheduleMigrationCleanup(srcID)
                        return
                    case .cancelled:
                        self.migrations[srcID]?.phase = .cancelled
                        self.scheduleMigrationCleanup(srcID)
                        return
                    case .failed:
                        if var cur = self.migrations[srcID] {
                            cur.phase = .failed
                            cur.error = prog.error
                            self.migrations[srcID] = cur
                        }
                        Haptic.error.play()
                        return
                    case .waitingTurn:
                        self.updateActiveMigrationProgress(srcID, phase: .waiting, prog: prog)
                    case .preparing:
                        self.updateActiveMigrationProgress(srcID, phase: .preparing, prog: prog)
                    case .transferring:
                        self.updateActiveMigrationProgress(srcID, phase: .transferring, prog: prog)
                    case .restoring:
                        self.updateActiveMigrationProgress(srcID, phase: .restoring, prog: prog)
                    case .finalizing:
                        self.updateActiveMigrationProgress(srcID, phase: .finalizing, prog: prog)
                    default:
                        break
                    }
                }
            } catch is CancellationError {
                return
            } catch {
                if var cur = self.migrations[srcID] {
                    cur.phase = .failed
                    cur.error = error.localizedDescription
                    self.migrations[srcID] = cur
                }
                Haptic.error.play()
            }
        }
        migrationTasks[srcID] = task
    }

    private func updateActiveMigrationProgress(
        _ srcID: String,
        phase: SessionMigrationJob.Phase,
        prog: Hermesh_Local_V1_MigrateSessionProgress
    ) {
        guard var cur = migrations[srcID] else { return }
        cur.phase = phase
        cur.bytesTransferred = prog.bytesTransferred
        cur.bytesTotal = max(prog.bytesTotal, 1)
        if !prog.newSessionID.isEmpty { cur.newSessionID = prog.newSessionID }
        migrations[srcID] = cur
    }

    private func scheduleMigrationCleanup(_ srcID: String) {
        migrationClearTasks.removeValue(forKey: srcID)?.cancel()
        migrationClearTasks[srcID] = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .seconds(2.5))
            guard !Task.isCancelled else { return }
            self?.migrations.removeValue(forKey: srcID)
            self?.migrationClearTasks.removeValue(forKey: srcID)
        }
    }

    func cancelSessionMigration(_ sourceSessionID: String) {
        guard let job = migrations[sourceSessionID] else { return }
        let migID = job.migrationID
        migrationTasks.removeValue(forKey: sourceSessionID)?.cancel()
        migrations[sourceSessionID]?.phase = .cancelled
        scheduleMigrationCleanup(sourceSessionID)
        guard let api, !migID.isEmpty, !migID.hasPrefix("local-") else { return }
        Task {
            _ = try? await api.cancelSessionMigration(migID)
        }
    }

    func retrySessionMigration(_ sourceSessionID: String) {
        guard let job = migrations[sourceSessionID],
              let s = session(sourceSessionID) else { return }
        startSessionMigration(
            StartSessionMigrationParams(
                session: s,
                targetMachineID: job.targetMachineID,
                targetProjectID: job.targetProjectID,
                targetModel: job.targetModel,
                runningPolicy: job.runningPolicy,
                excludePaths: job.excludePaths,
                allowLargeTransfer: job.allowLargeTransfer,
                queuedPrompt: job.queuedPrompt
            )
        )
    }

    func dismissSessionMigration(_ sourceSessionID: String) {
        migrationClearTasks.removeValue(forKey: sourceSessionID)?.cancel()
        migrations.removeValue(forKey: sourceSessionID)
    }

    func openMigratedSession(from sourceSessionID: String, to newSessionID: String) {
        hideKeyboard()
        accountPresented = false
        inspectSessionsGit([newSessionID])
        if drawerOpen {
            open(.session(newSessionID))
            return
        }
        if path.last == .session(sourceSessionID) {
            path[path.count - 1] = .session(newSessionID)
            return
        }
        if path.isEmpty, case .session(let cur) = root, cur == sourceSessionID {
            open(.session(newSessionID))
            return
        }
        openSession(newSessionID)
    }
}
