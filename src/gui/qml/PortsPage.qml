import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// Where other programs on this device find the services.
ScrollView {
    id: page
    readonly property string title: qsTr("Ports for programs")
    contentWidth: availableWidth
    readonly property var s: core.state
    readonly property bool tls: !!(s.features || {}).tls

    ColumnLayout {
        width: page.availableWidth
        spacing: 12

        Note { Layout.fillWidth: true; Layout.margins: 16; Layout.bottomMargin: 0; text: qsTr("If another program already uses one of these ports, or you prefer another, change it here. Then change it in the programs that connect to it, too. Only programs on this device can connect.") }
        Repeater {
            model: [
                ["imap", qsTr("Incoming mail (IMAP)")],
                ["smtp", qsTr("Outgoing mail (SMTP)")],
                ["dav", qsTr("Calendars, notes, contacts (CalDAV, CardDAV)")],
                ["ldap", qsTr("Looking up contacts (LDAP)")],
                ["nntp", qsTr("Groups (NNTP)")],
                ["matrix", qsTr("Chat (Matrix)")],
                ["xmpp", qsTr("Chat (XMPP)")],
                ["syncthing", qsTr("Relay for Syncthing")]
            ]
            Card {
                id: row
                required property var modelData
                readonly property string name: modelData[0]
                readonly property var now: (page.s.ports || {})[name] || ({ port: 0, tls: 0 })
                readonly property var service: (page.s.services || []).find(x => x.name === name) || ({})
                readonly property bool tls: page.tls && now.tls > 0 // not all have such a port
                property int port: 0 // as shown
                property int secured: 0
                readonly property bool other: plain.text !== String(port) || tls && secure.text !== String(secured)
                property bool busy: false
                function show() { port = now.port; secured = now.tls || 0; plain.text = port; secure.text = secured }
                function ask(port) {
                    busy = true
                    core.call("port", { name: name, port: port }, (r, error) => {
                        busy = false
                        if (error)
                            window.say(/in use/.test(error) ? qsTr("Another program uses that port. Nothing was changed.") : error)
                    })
                }
                // Not while something is typed.
                function renew() { if (now.port !== port || (now.tls || 0) !== secured) show() }
                onNowChanged: Qt.callLater(renew) // not while "other" is being worked out
                Component.onCompleted: show()
                Layout.leftMargin: 12
                Layout.rightMargin: 12

                Note { Layout.fillWidth: true; font.bold: true; text: row.modelData[1] }
                component Port: TextField {
                    Layout.preferredWidth: 90
                    inputMethodHints: Qt.ImhDigitsOnly
                    validator: IntValidator { bottom: 1; top: 65535 }
                }
                GridLayout {
                    columns: 2
                    Label { text: qsTr("Port") }
                    Port { id: plain; Accessible.name: qsTr("Port for %1").arg(row.modelData[1]) }
                    Label { visible: row.tls; text: qsTr("Port with encryption") }
                    Port { id: secure; visible: row.tls; Accessible.name: qsTr("Port with encryption for %1").arg(row.modelData[1]) }
                }
                Note { Layout.fillWidth: true; visible: !!row.service.problem; color: window.bad; text: /in use/.test(row.service.problem || "") ? qsTr("Not available, as another program uses this port.") : qsTr("Not available: %1").arg(row.service.problem || "") }
                Note { Layout.fillWidth: true; visible: !!row.service.tlsProblem; color: window.bad; text: /in use/.test(row.service.tlsProblem || "") ? qsTr("Without encryption only, as another program uses the other port.") : qsTr("Without encryption only: %1").arg(row.service.tlsProblem || "") }
                Note { Layout.fillWidth: true; minor: true; visible: !(page.s.features || {})[row.name]; text: qsTr("Switched off") }
                RowLayout {
                    Button {
                        text: qsTr("Change")
                        enabled: row.other && !row.busy && plain.acceptableInput && (!row.tls || secure.acceptableInput)
                        // The one with encryption follows the other, unless it was chosen.
                        onClicked: row.ask({ port: Number(plain.text), tls: row.tls && secure.text !== String(row.now.tls) ? Number(secure.text) : !row.now.tls || row.now.tls === row.now.port + 10000 || row.now.tls === row.now.port - 10000 ? 0 : row.now.tls })
                    }
                    Button { flat: true; text: qsTr("The usual"); enabled: !row.busy; Accessible.name: qsTr("The usual port for %1").arg(row.modelData[1]); onClicked: row.ask({}) }
                }
            }
        }
        Item { implicitHeight: 4 }
    }
}
