package io.hermesh.android.ui

import android.util.Log
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.Reply
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material.icons.automirrored.outlined.ArrowForward
import androidx.compose.material.icons.automirrored.outlined.Article
import androidx.compose.material.icons.automirrored.outlined.Backspace
import androidx.compose.material.icons.automirrored.outlined.Comment
import androidx.compose.material.icons.automirrored.outlined.FormatIndentIncrease
import androidx.compose.material.icons.automirrored.outlined.HelpOutline
import androidx.compose.material.icons.automirrored.outlined.KeyboardReturn
import androidx.compose.material.icons.automirrored.outlined.OpenInNew
import androidx.compose.material.icons.automirrored.outlined.Reply
import androidx.compose.material.icons.automirrored.outlined.Undo
import androidx.compose.material.icons.automirrored.outlined.ViewSidebar
import androidx.compose.material.icons.filled.AccountCircle
import androidx.compose.material.icons.filled.ArrowCircleUp
import androidx.compose.material.icons.filled.Bolt
import androidx.compose.material.icons.filled.Cancel
import androidx.compose.material.icons.filled.CheckBox
import androidx.compose.material.icons.filled.CheckCircle
import androidx.compose.material.icons.filled.Circle
import androidx.compose.material.icons.filled.Cloud
import androidx.compose.material.icons.filled.Computer
import androidx.compose.material.icons.filled.DesktopMac
import androidx.compose.material.icons.filled.Error
import androidx.compose.material.icons.filled.Favorite
import androidx.compose.material.icons.filled.Folder
import androidx.compose.material.icons.filled.FrontHand
import androidx.compose.material.icons.filled.Group
import androidx.compose.material.icons.filled.Info
import androidx.compose.material.icons.filled.Key
import androidx.compose.material.icons.filled.Keyboard
import androidx.compose.material.icons.filled.Layers
import androidx.compose.material.icons.filled.Lock
import androidx.compose.material.icons.filled.NotificationsActive
import androidx.compose.material.icons.filled.PauseCircle
import androidx.compose.material.icons.filled.Person
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.Security
import androidx.compose.material.icons.filled.Stop
import androidx.compose.material.icons.filled.Storage
import androidx.compose.material.icons.filled.SwapHorizontalCircle
import androidx.compose.material.icons.filled.Terminal
import androidx.compose.material.icons.filled.Verified
import androidx.compose.material.icons.filled.Warning
import androidx.compose.material.icons.filled.WbSunny
import androidx.compose.material.icons.outlined.AccountCircle
import androidx.compose.material.icons.outlined.AccountTree
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.Apps
import androidx.compose.material.icons.outlined.Archive
import androidx.compose.material.icons.outlined.ArrowCircleDown
import androidx.compose.material.icons.outlined.ArrowDownward
import androidx.compose.material.icons.outlined.ArrowUpward
import androidx.compose.material.icons.outlined.AttachFile
import androidx.compose.material.icons.outlined.AutoAwesome
import androidx.compose.material.icons.outlined.BackHand
import androidx.compose.material.icons.outlined.BarChart
import androidx.compose.material.icons.outlined.Block
import androidx.compose.material.icons.outlined.Bolt
import androidx.compose.material.icons.outlined.Bookmark
import androidx.compose.material.icons.outlined.Cable
import androidx.compose.material.icons.outlined.Calculate
import androidx.compose.material.icons.outlined.CalendarMonth
import androidx.compose.material.icons.outlined.CameraAlt
import androidx.compose.material.icons.outlined.ChatBubbleOutline
import androidx.compose.material.icons.outlined.Check
import androidx.compose.material.icons.outlined.CheckBox
import androidx.compose.material.icons.outlined.CheckBoxOutlineBlank
import androidx.compose.material.icons.outlined.CheckCircle
import androidx.compose.material.icons.outlined.Checklist
import androidx.compose.material.icons.outlined.ChevronLeft
import androidx.compose.material.icons.outlined.ChevronRight
import androidx.compose.material.icons.outlined.Circle
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.CloseFullscreen
import androidx.compose.material.icons.outlined.CloudOff
import androidx.compose.material.icons.outlined.Code
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.ContentPaste
import androidx.compose.material.icons.outlined.Contrast
import androidx.compose.material.icons.outlined.CreateNewFolder
import androidx.compose.material.icons.outlined.Delete
import androidx.compose.material.icons.outlined.Description
import androidx.compose.material.icons.outlined.DesktopWindows
import androidx.compose.material.icons.outlined.Devices
import androidx.compose.material.icons.outlined.Difference
import androidx.compose.material.icons.outlined.Dns
import androidx.compose.material.icons.outlined.Download
import androidx.compose.material.icons.outlined.DragHandle
import androidx.compose.material.icons.outlined.Edit
import androidx.compose.material.icons.outlined.EditNote
import androidx.compose.material.icons.outlined.Email
import androidx.compose.material.icons.outlined.ErrorOutline
import androidx.compose.material.icons.outlined.Extension
import androidx.compose.material.icons.outlined.FilterList
import androidx.compose.material.icons.outlined.Fingerprint
import androidx.compose.material.icons.outlined.Folder
import androidx.compose.material.icons.outlined.FormatColorText
import androidx.compose.material.icons.outlined.Forum
import androidx.compose.material.icons.outlined.Functions
import androidx.compose.material.icons.outlined.GppGood
import androidx.compose.material.icons.outlined.Highlight
import androidx.compose.material.icons.outlined.History
import androidx.compose.material.icons.outlined.HourglassEmpty
import androidx.compose.material.icons.outlined.Hub
import androidx.compose.material.icons.outlined.Inbox
import androidx.compose.material.icons.outlined.Info
import androidx.compose.material.icons.outlined.Inventory2
import androidx.compose.material.icons.outlined.Key
import androidx.compose.material.icons.outlined.Keyboard
import androidx.compose.material.icons.outlined.KeyboardArrowDown
import androidx.compose.material.icons.outlined.KeyboardArrowUp
import androidx.compose.material.icons.outlined.KeyboardHide
import androidx.compose.material.icons.outlined.Language
import androidx.compose.material.icons.outlined.Laptop
import androidx.compose.material.icons.outlined.Layers
import androidx.compose.material.icons.outlined.Lightbulb
import androidx.compose.material.icons.outlined.Link
import androidx.compose.material.icons.outlined.LinkOff
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.Memory
import androidx.compose.material.icons.outlined.MenuBook
import androidx.compose.material.icons.outlined.Mic
import androidx.compose.material.icons.outlined.Monitor
import androidx.compose.material.icons.outlined.MoreHoriz
import androidx.compose.material.icons.outlined.Mouse
import androidx.compose.material.icons.outlined.NorthEast
import androidx.compose.material.icons.outlined.Notes
import androidx.compose.material.icons.outlined.NotificationsNone
import androidx.compose.material.icons.outlined.NotificationsOff
import androidx.compose.material.icons.outlined.OpenInFull
import androidx.compose.material.icons.outlined.Pause
import androidx.compose.material.icons.outlined.Person
import androidx.compose.material.icons.outlined.PersonAdd
import androidx.compose.material.icons.outlined.PersonRemove
import androidx.compose.material.icons.outlined.PhoneIphone
import androidx.compose.material.icons.outlined.Photo
import androidx.compose.material.icons.outlined.PhotoLibrary
import androidx.compose.material.icons.outlined.PlayCircle
import androidx.compose.material.icons.outlined.Power
import androidx.compose.material.icons.outlined.Psychology
import androidx.compose.material.icons.outlined.PushPin
import androidx.compose.material.icons.outlined.QrCode
import androidx.compose.material.icons.outlined.QrCodeScanner
import androidx.compose.material.icons.outlined.QuestionAnswer
import androidx.compose.material.icons.outlined.RadioButtonChecked
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Remove
import androidx.compose.material.icons.outlined.Route
import androidx.compose.material.icons.outlined.Schedule
import androidx.compose.material.icons.outlined.ScreenShare
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material.icons.outlined.Sensors
import androidx.compose.material.icons.outlined.Settings
import androidx.compose.material.icons.outlined.Share
import androidx.compose.material.icons.outlined.Shield
import androidx.compose.material.icons.outlined.ShowChart
import androidx.compose.material.icons.outlined.SignalWifiStatusbarConnectedNoInternet4
import androidx.compose.material.icons.outlined.Speed
import androidx.compose.material.icons.outlined.Star
import androidx.compose.material.icons.outlined.StopCircle
import androidx.compose.material.icons.outlined.Storage
import androidx.compose.material.icons.outlined.SwapHoriz
import androidx.compose.material.icons.outlined.SwapVert
import androidx.compose.material.icons.outlined.Sync
import androidx.compose.material.icons.outlined.Tag
import androidx.compose.material.icons.outlined.Terminal
import androidx.compose.material.icons.outlined.TimerOff
import androidx.compose.material.icons.outlined.TouchApp
import androidx.compose.material.icons.outlined.Tune
import androidx.compose.material.icons.outlined.Unarchive
import androidx.compose.material.icons.outlined.UnfoldMore
import androidx.compose.material.icons.outlined.VerticalAlignBottom
import androidx.compose.material.icons.outlined.Visibility
import androidx.compose.material.icons.outlined.VisibilityOff
import androidx.compose.material.icons.outlined.Web
import androidx.compose.material.icons.outlined.WebAsset
import androidx.compose.material.icons.outlined.Wifi
import androidx.compose.material.icons.outlined.WifiOff
import androidx.compose.ui.graphics.vector.ImageVector

/**
 * The symbols the iOS app names (SF Symbols), as the closest Material Symbols: one name for both apps, so a page's
 * code reads as the iOS page's. A name not mapped yet draws a neutral dot and is logged once.
 */
object Symbols {
    private val map: Map<String, ImageVector> = mapOf(
        "antenna.radiowaves.left.and.right" to Icons.Outlined.Sensors,
        "apple.logo" to Icons.Outlined.Laptop,
        "apple.terminal" to Icons.Outlined.Terminal,
        "archivebox" to Icons.Outlined.Archive,
        "arrow.clockwise" to Icons.Outlined.Refresh,
        "arrow.trianglehead.2.clockwise" to Icons.Outlined.Sync,
        "arrow.down" to Icons.Outlined.ArrowDownward,
        "arrow.down.circle" to Icons.Outlined.ArrowCircleDown,
        "arrow.down.right.and.arrow.up.left" to Icons.Outlined.CloseFullscreen,
        "arrow.up.left.and.arrow.down.right" to Icons.Outlined.OpenInFull,
        "arrow.down.to.line" to Icons.Outlined.VerticalAlignBottom,
        "arrow.left.arrow.right" to Icons.Outlined.SwapHoriz,
        "arrow.left.arrow.right.circle.fill" to Icons.Filled.SwapHorizontalCircle,
        "arrow.right" to Icons.AutoMirrored.Outlined.ArrowForward,
        "arrow.left" to Icons.AutoMirrored.Outlined.ArrowBack,
        "arrow.triangle.branch" to Icons.Outlined.AccountTree,
        "arrow.up" to Icons.Outlined.ArrowUpward,
        "arrow.up.arrow.down" to Icons.Outlined.SwapVert,
        "arrow.up.circle.fill" to Icons.Filled.ArrowCircleUp,
        "arrow.up.right" to Icons.Outlined.NorthEast,
        "arrow.up.right.square" to Icons.AutoMirrored.Outlined.OpenInNew,
        "arrow.uturn.backward" to Icons.AutoMirrored.Outlined.Undo,
        "arrowshape.turn.up.left" to Icons.AutoMirrored.Outlined.Reply,
        "arrowshape.turn.up.left.fill" to Icons.AutoMirrored.Filled.Reply,
        "bell.badge.fill" to Icons.Filled.NotificationsActive,
        "bell" to Icons.Outlined.NotificationsNone,
        "bell.slash" to Icons.Outlined.NotificationsOff,
        "bolt" to Icons.Outlined.Bolt,
        "bolt.fill" to Icons.Filled.Bolt,
        "bolt.horizontal.circle.fill" to Icons.Filled.Bolt,
        "book.closed" to Icons.Outlined.MenuBook,
        "book" to Icons.Outlined.MenuBook,
        "brain" to Icons.Outlined.Psychology,
        "checklist" to Icons.Outlined.Checklist,
        "macwindow" to Icons.Outlined.WebAsset,
        "bookmark" to Icons.Outlined.Bookmark,
        "bubble.left" to Icons.Outlined.ChatBubbleOutline,
        "bubble.left.and.text.bubble.right" to Icons.Outlined.Forum,
        "cable.connector" to Icons.Outlined.Cable,
        "camera" to Icons.Outlined.CameraAlt,
        "character.cursor.ibeam" to Icons.Outlined.FormatColorText,
        "checkmark" to Icons.Outlined.Check,
        "checkmark.circle" to Icons.Outlined.CheckCircle,
        "checkmark.circle.fill" to Icons.Filled.CheckCircle,
        "checkmark.seal.fill" to Icons.Filled.Verified,
        "checkmark.shield" to Icons.Outlined.GppGood,
        "checkmark.shield.fill" to Icons.Filled.Security,
        "checkmark.square" to Icons.Outlined.CheckBox,
        "checkmark.square.fill" to Icons.Filled.CheckBox,
        "square" to Icons.Outlined.CheckBoxOutlineBlank,
        "chevron.backward" to Icons.Outlined.ChevronLeft,
        "chevron.left" to Icons.Outlined.ChevronLeft,
        "chevron.forward" to Icons.Outlined.ChevronRight,
        "chevron.right" to Icons.Outlined.ChevronRight,
        "chevron.compact.right" to Icons.Outlined.ChevronRight,
        "chevron.down" to Icons.Outlined.KeyboardArrowDown,
        "chevron.up" to Icons.Outlined.KeyboardArrowUp,
        "chevron.up.chevron.down" to Icons.Outlined.UnfoldMore,
        "chevron.left.forwardslash.chevron.right" to Icons.Outlined.Code,
        "circle.inset.filled" to Icons.Outlined.RadioButtonChecked,
        "circle.fill" to Icons.Filled.Circle,
        "circle" to Icons.Outlined.Circle,
        "circle.lefthalf.filled" to Icons.Outlined.Contrast,
        "clock" to Icons.Outlined.Schedule,
        "clock.arrow.circlepath" to Icons.Outlined.History,
        "clock.badge.xmark" to Icons.Outlined.TimerOff,
        "cloud.fill" to Icons.Filled.Cloud,
        "cpu" to Icons.Outlined.Memory,
        "cursorarrow.motionlines" to Icons.Outlined.Mouse,
        "delete.left" to Icons.AutoMirrored.Outlined.Backspace,
        "desktopcomputer" to Icons.Outlined.DesktopWindows,
        "display" to Icons.Outlined.Monitor,
        "doc" to Icons.Outlined.Description,
        "doc.on.doc" to Icons.Outlined.ContentCopy,
        "doc.on.clipboard" to Icons.Outlined.ContentPaste,
        "doc.text" to Icons.AutoMirrored.Outlined.Article,
        "ellipsis" to Icons.Outlined.MoreHoriz,
        "ellipsis.circle" to Icons.Outlined.MoreHoriz,
        "envelope" to Icons.Outlined.Email,
        "exclamationmark" to Icons.Outlined.ErrorOutline,
        "exclamationmark.circle" to Icons.Outlined.ErrorOutline,
        "exclamationmark.circle.fill" to Icons.Filled.Error,
        "exclamationmark.triangle" to Icons.Filled.Warning,
        "exclamationmark.triangle.fill" to Icons.Filled.Warning,
        "externaldrive.badge.exclamationmark" to Icons.Outlined.Storage,
        "externaldrive.fill" to Icons.Filled.Storage,
        "eye" to Icons.Outlined.Visibility,
        "eye.slash" to Icons.Outlined.VisibilityOff,
        "faceid" to Icons.Outlined.Fingerprint,
        "folder" to Icons.Outlined.Folder,
        "folder.fill" to Icons.Filled.Folder,
        "folder.badge.plus" to Icons.Outlined.CreateNewFolder,
        "function" to Icons.Outlined.Functions,
        "gauge.with.dots.needle.67percent" to Icons.Outlined.Speed,
        "gauge.with.dots.needle.bottom.50percent" to Icons.Outlined.Speed,
        "gearshape" to Icons.Outlined.Settings,
        "globe" to Icons.Outlined.Language,
        "hand.raised" to Icons.Outlined.BackHand,
        "hand.raised.fill" to Icons.Filled.FrontHand,
        "hand.tap" to Icons.Outlined.TouchApp,
        "heart.fill" to Icons.Filled.Favorite,
        "highlighter" to Icons.Outlined.Highlight,
        "icloud.slash" to Icons.Outlined.CloudOff,
        "info.circle" to Icons.Outlined.Info,
        "info.circle.fill" to Icons.Filled.Info,
        "iphone" to Icons.Outlined.PhoneIphone,
        "iphone.gen3" to Icons.Outlined.PhoneIphone,
        "key" to Icons.Outlined.Key,
        "key.fill" to Icons.Filled.Key,
        "keyboard" to Icons.Outlined.Keyboard,
        "keyboard.fill" to Icons.Filled.Keyboard,
        "keyboard.chevron.compact.down" to Icons.Outlined.KeyboardHide,
        "laptopcomputer" to Icons.Outlined.Laptop,
        "laptopcomputer.and.iphone" to Icons.Outlined.Devices,
        "macbook" to Icons.Outlined.Laptop,
        "macmini.fill" to Icons.Filled.Computer,
        "macpro.gen3.fill" to Icons.Filled.Computer,
        "macstudio.fill" to Icons.Filled.DesktopMac,
        "line.3.horizontal.decrease" to Icons.Outlined.FilterList,
        "line.3.horizontal" to Icons.Outlined.DragHandle,
        "link" to Icons.Outlined.Link,
        "list.bullet.indent" to Icons.AutoMirrored.Outlined.FormatIndentIncrease,
        "lock" to Icons.Outlined.Lock,
        "lock.fill" to Icons.Filled.Lock,
        "magnifyingglass" to Icons.Outlined.Search,
        "minus" to Icons.Outlined.Remove,
        "number" to Icons.Outlined.Tag,
        "pause" to Icons.Outlined.Pause,
        "pause.circle.fill" to Icons.Filled.PauseCircle,
        "pencil" to Icons.Outlined.Edit,
        "person" to Icons.Outlined.Person,
        "person.fill" to Icons.Filled.Person,
        "person.2.fill" to Icons.Filled.Group,
        "person.crop.circle" to Icons.Outlined.AccountCircle,
        "person.crop.circle.fill" to Icons.Filled.AccountCircle,
        "photo" to Icons.Outlined.Photo,
        "photo.on.rectangle" to Icons.Outlined.PhotoLibrary,
        "pin" to Icons.Outlined.PushPin,
        "pin.slash" to Icons.Outlined.PushPin,
        "play.circle" to Icons.Outlined.PlayCircle,
        "play.fill" to Icons.Filled.PlayArrow,
        "plus" to Icons.Outlined.Add,
        "plus.forwardslash.minus" to Icons.Outlined.Calculate,
        "point.topleft.down.to.point.bottomright.curvepath" to Icons.Outlined.Route,
        "powerplug" to Icons.Outlined.Power,
        "puzzlepiece.extension" to Icons.Outlined.Extension,
        "qrcode.viewfinder" to Icons.Outlined.QrCodeScanner,
        "qrcode" to Icons.Outlined.QrCode,
        "questionmark.bubble" to Icons.Outlined.QuestionAnswer,
        "questionmark.circle" to Icons.AutoMirrored.Outlined.HelpOutline,
        "return" to Icons.AutoMirrored.Outlined.KeyboardReturn,
        "server.rack" to Icons.Outlined.Dns,
        "sidebar.right" to Icons.AutoMirrored.Outlined.ViewSidebar,
        "sparkle" to Icons.Outlined.AutoAwesome,
        "sparkles" to Icons.Outlined.AutoAwesome,
        "square.and.arrow.down" to Icons.Outlined.Download,
        "square.and.arrow.up" to Icons.Outlined.Share,
        "square.and.pencil" to Icons.Outlined.EditNote,
        "square.stack.3d.up" to Icons.Outlined.Layers,
        "square.stack.3d.up.fill" to Icons.Filled.Layers,
        "stop.circle" to Icons.Outlined.StopCircle,
        "stop.fill" to Icons.Filled.Stop,
        "sun.max.fill" to Icons.Filled.WbSunny,
        "swift" to Icons.Outlined.Code,
        "switch.2" to Icons.Outlined.Tune,
        "terminal" to Icons.Outlined.Terminal,
        "terminal.fill" to Icons.Filled.Terminal,
        "text.append" to Icons.Outlined.Notes,
        "text.bubble" to Icons.AutoMirrored.Outlined.Comment,
        "trash" to Icons.Outlined.Delete,
        "tray" to Icons.Outlined.Inbox,
        "tray.2" to Icons.Outlined.Inventory2,
        "tray.and.arrow.up" to Icons.Outlined.Unarchive,
        "viewfinder" to Icons.Outlined.QrCodeScanner,
        "waveform.path.ecg" to Icons.Outlined.ShowChart,
        "wifi" to Icons.Outlined.Wifi,
        "wifi.exclamationmark" to Icons.Outlined.SignalWifiStatusbarConnectedNoInternet4,
        "wifi.slash" to Icons.Outlined.WifiOff,
        "xmark" to Icons.Outlined.Close,
        "xmark.circle.fill" to Icons.Filled.Cancel,
        "star" to Icons.Outlined.Star,
        "app" to Icons.Outlined.Apps,
        "chart.bar" to Icons.Outlined.BarChart,
        "calendar" to Icons.Outlined.CalendarMonth,
        "hourglass" to Icons.Outlined.HourglassEmpty,
        "paperclip" to Icons.Outlined.AttachFile,
        "mic" to Icons.Outlined.Mic,
        "network" to Icons.Outlined.Hub,
        "shield" to Icons.Outlined.Shield,
        "link.badge.minus" to Icons.Outlined.LinkOff,
        "nosign" to Icons.Outlined.Block,
        "lightbulb" to Icons.Outlined.Lightbulb,
        "rectangle.on.rectangle" to Icons.Outlined.ScreenShare,
        "person.badge.plus" to Icons.Outlined.PersonAdd,
        "person.crop.circle.badge.minus" to Icons.Outlined.PersonRemove,
        "plusminus" to Icons.Outlined.Difference,
        "browser" to Icons.Outlined.Web,
        "hermesh.menu" to MenuGlyph,
        "hermesh.cat" to HerCatGlyph,
    )

    private val missing = HashSet<String>()

    /** The symbol for an iOS name. */
    operator fun get(name: String): ImageVector {
        map[name]?.let { return it }
        if (missing.add(name)) Log.w("hermesh.symbols", "no symbol for $name")
        return Icons.Filled.Circle
    }

    fun has(name: String) = name in map
}
