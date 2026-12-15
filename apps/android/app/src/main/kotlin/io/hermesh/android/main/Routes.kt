package io.hermesh.android.main

import androidx.compose.runtime.Composable
import io.hermesh.android.Route
import io.hermesh.android.links.EnvironmentHerView
import io.hermesh.android.links.EnvironmentNameView
import io.hermesh.android.links.EnvironmentScreenView
import io.hermesh.android.links.EnvironmentView
import io.hermesh.android.links.EnvironmentsView
import io.hermesh.android.links.ProjectView
import io.hermesh.android.links.ProjectsView
import io.hermesh.android.links.StorageProjectView
import io.hermesh.android.links.StorageView

/** The page a route in a navigation stack shows. */
@Composable
fun RoutePage(route: Route) {
    when (route) {
        Route.Sessions -> SessionsHubView(isRoot = false)
        is Route.Session -> androidx.compose.runtime.key(route.id) { io.hermesh.android.session.SessionOrHerPage(route.id, isRoot = false) }
        Route.Machines -> EnvironmentsView(isRoot = false)
        Route.Grants -> io.hermesh.android.links.GrantsView(isRoot = false)
        Route.Account -> io.hermesh.android.sheets.AccountView()
        Route.Sharing -> io.hermesh.android.session.SharingSettingsView()
        Route.Devices -> io.hermesh.android.sheets.DevicesView()
        Route.Appearance -> io.hermesh.android.sheets.AppearanceView()
        Route.Notifications -> io.hermesh.android.sheets.NotificationsView()
        Route.NetworkDiagnostics -> io.hermesh.android.sheets.NetworkDiagnosticsView()
        Route.Erase -> io.hermesh.android.sheets.EraseView()
        is Route.Grant -> io.hermesh.android.links.GrantView(route.id)
        is Route.Machine -> EnvironmentView(route.id)
        is Route.EnvironmentName -> EnvironmentNameView(route.machine)
        is Route.Projects -> ProjectsView(route.machine)
        is Route.Providers -> io.hermesh.android.links.ProvidersView(route.machine)
        is Route.MachineAgent -> io.hermesh.android.links.MachineAgentView(route.machine, route.provider)
        is Route.ProviderHistory -> io.hermesh.android.links.ProviderHistoryView(route.machine)
        is Route.Network -> io.hermesh.android.links.EnvironmentNetworkView(route.machine)
        is Route.Project -> ProjectView(route.machine, route.project)
        is Route.EnvironmentHer -> EnvironmentHerView(route.machine)
        is Route.RemoteDesktop -> EnvironmentScreenView(route.machine)
        is Route.Storage -> StorageView(route.machine)
        is Route.StorageProject -> StorageProjectView(route.machine, route.project)
        is Route.SessionFile -> io.hermesh.android.session.SessionFilePage(route.session, route.turn, route.path, route.line, route.lastLine)
        is Route.SessionFolder -> androidx.compose.runtime.key(route.session, route.folder) { io.hermesh.android.session.SessionFolderPage(route.session, route.folder) }
        is Route.SessionAttachment -> io.hermesh.android.session.SessionAttachmentPage(route.session, route.machine, route.ref)
        Route.Progress -> io.hermesh.android.her.ProgressPage()
        Route.Routines -> io.hermesh.android.her.RoutinesPage()
        Route.HerConnectors -> io.hermesh.android.her.HerConnectorsPage()
        Route.HerChannels -> io.hermesh.android.her.HerChannelsPage()
        is Route.HerChannelAdd -> androidx.compose.runtime.key(route.channel) { io.hermesh.android.her.HerChannelAddPage(route.channel) }
        is Route.HerChannelAccount -> androidx.compose.runtime.key(route.id) { io.hermesh.android.her.HerChannelAccountPage(route.id) }
        is Route.HerChannelPlace -> androidx.compose.runtime.key(route.account, route.place) { io.hermesh.android.her.HerChannelPlacePage(route.account, route.place) }
        Route.HerMemory -> io.hermesh.android.her.HerMemoryRoute()
        Route.HerSettings -> io.hermesh.android.her.HerSettings()
        Route.HerModel -> io.hermesh.android.her.HerModelPage()
        Route.HerModelChoice -> io.hermesh.android.her.HerModelChoicePage()
        is Route.HerProvider -> androidx.compose.runtime.key(route.id) { io.hermesh.android.her.HerProviderPage(route.id) }
        Route.HerEnvironment -> io.hermesh.android.her.HerEnvironmentSettings()
        Route.HerStorage -> io.hermesh.android.her.HerStoragePage()
        Route.HerConsole -> io.hermesh.android.her.HerConsolePage()
        Route.HerFiles -> io.hermesh.android.her.HerFilesPage()
        Route.HerSkills -> io.hermesh.android.her.HerSkillsPage()
        is Route.HerSkill -> androidx.compose.runtime.key(route.folder) { io.hermesh.android.her.HerSkillPage(route.folder) }
        Route.HerSearch -> io.hermesh.android.her.HerSearchPage()
        Route.HerBrowser -> io.hermesh.android.her.HerBrowserPage()
        is Route.HerConnector -> androidx.compose.runtime.key(route.name) { io.hermesh.android.her.HerConnectorPage(route.name) }
        is Route.HerConnectorTools -> androidx.compose.runtime.key(route.name) { io.hermesh.android.her.HerConnectorToolsPage(route.name) }
        is Route.HerConnectorGroup -> androidx.compose.runtime.key(route.id) { io.hermesh.android.her.HerConnectorGroupPage(route.id) }
        is Route.Routine -> androidx.compose.runtime.key(route.id) { io.hermesh.android.her.RoutinePage(route.id) }
        is Route.RoutineRun -> androidx.compose.runtime.key(route.routine, route.run) { io.hermesh.android.her.RoutineRunPage(route.routine, route.run) }
        is Route.ProgressAgent -> androidx.compose.runtime.key(route.id) { io.hermesh.android.her.ProgressAgentPage(route.id) }
    }
}
