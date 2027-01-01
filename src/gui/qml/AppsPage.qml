import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// Which apps of this phone show their notifications on other devices.
ScrollView {
    id: page
    readonly property string title: qsTr("Apps")
    readonly property var apps: core.state.apps || ({})
    contentWidth: availableWidth

    ColumnLayout {
        width: page.availableWidth
        spacing: 4
        Note { Layout.fillWidth: true; Layout.margins: 16; text: qsTr("Notifications of these apps are shown on the devices that may see them. Leave out those with private things, such as codes of your bank. An app appears here once it has had a notification.") }
        Repeater {
            model: Object.keys(page.apps).sort((a, b) => page.apps[a].name.localeCompare(page.apps[b].name))
            CheckBox {
                required property string modelData
                Layout.fillWidth: true
                Layout.leftMargin: 12
                text: window.plain((page.apps[modelData] || {}).name || modelData)
                checked: !(page.apps[modelData] || {}).hide
                onToggled: window.ask("mirror.hide", { name: modelData, yes: !checked })
            }
        }
    }
}
