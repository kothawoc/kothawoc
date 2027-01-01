import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: page
    readonly property string title: withFriend ? qsTr("Connect with someone") : qsTr("Pair a device")
    property bool friend: false // for another person, not an own device
    readonly property bool withFriend: p.phase === "" ? friend : p.friend === true
    property bool reading: false // opened to read a code: only then use the camera
    readonly property var p: core.state.pair || ({ phase: "" })
    contentWidth: availableWidth

    function leave() { core.call("pair.cancel") }
    function use(text) { window.ask("pair.read", { code: text, kind: page.friend ? "friend" : "" }) }

    ColumnLayout {
        width: page.availableWidth
        spacing: 16

        // Showing the code.
        ColumnLayout {
            visible: page.p.phase === "show"
            Layout.fillWidth: true
            Layout.margins: 16
            spacing: 12
            Note { Layout.fillWidth: true; text: page.withFriend ? qsTr("The other person chooses \"Read code\" under People, and points their camera here.") : qsTr("On the other device, choose \"Read code\" and point its camera here.") }
            Image {
                Layout.alignment: Qt.AlignHCenter
                Layout.preferredWidth: Math.min(page.availableWidth - 32, 400)
                Layout.preferredHeight: Layout.preferredWidth
                source: page.p.qr || ""
                smooth: false
                fillMode: Image.PreserveAspectFit
                Accessible.name: qsTr("Pairing code")
            }
            Note {
                Layout.fillWidth: true
                minor: true
                visible: core.state.useTor === true && core.state.tor.ready !== true
                text: qsTr("Tor is still connecting. Until then this only works on the same network.")
            }
            Note { Layout.fillWidth: true; minor: true; text: page.withFriend ? qsTr("It works once, for five minutes. You are asked before anything is connected. It can also be sent as text.") : qsTr("It works once, for five minutes. Whoever reads it gets access to everything, so do not send it to others.") }
            Button { text: qsTr("Copy as text"); onClicked: core.copy(page.p.code) }
        }

        // Reading one.
        ColumnLayout {
            visible: page.p.phase === ""
            Layout.fillWidth: true
            Layout.margins: 16
            spacing: 12
            Loader {
                id: camera
                readonly property bool usable: item !== null && item.usable
                visible: usable
                Layout.fillWidth: true
                Layout.preferredHeight: width * 0.75
                active: core.scanner && page.reading && page.p.phase === "" && window.visible
                source: "ScanView.qml"
                Connections {
                    target: camera.item
                    function onFound(text) { page.use(text) }
                }
            }
            Note { Layout.fillWidth: true; text: camera.usable ? qsTr("Point the camera at the code on the other device, or paste it as text:") : qsTr("Paste the code that the other device shows:") }
            TextArea {
                id: code
                Layout.fillWidth: true
                Accessible.name: qsTr("Code of the other device")
                wrapMode: TextEdit.WrapAnywhere
                inputMethodHints: Qt.ImhNoPredictiveText | Qt.ImhSensitiveData
                placeholderText: page.friend ? "PERSONALSYNC:FRIEND1:\u2026" : "PERSONALSYNC:1:\u2026"
            }
            RowLayout {
                Button { text: qsTr("Paste"); onClicked: code.text = core.pasted() }
                Button { text: page.friend ? qsTr("Connect") : qsTr("Pair"); highlighted: true; enabled: code.text.trim() !== ""; onClicked: page.use(code.text) }
            }
        }

        // Waiting.
        ColumnLayout {
            visible: page.p.phase === "join"
            Layout.fillWidth: true
            Layout.margins: 32
            spacing: 16
            BusyIndicator { Layout.alignment: Qt.AlignHCenter; running: parent.visible }
            Note { Layout.fillWidth: true; horizontalAlignment: Text.AlignHCenter; text: page.p.text || "" }
        }

        // Two groups.
        ColumnLayout {
            visible: page.p.phase === "ask" && !page.withFriend
            Layout.fillWidth: true
            Layout.margins: 16
            spacing: 16
            onVisibleChanged: if (visible) reject.forceActiveFocus()
            Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: qsTr("Join two groups?") }
            Note {
                Layout.fillWidth: true
                textFormat: Text.PlainText
                text: qsTr("\"%1\" is already in a group with other devices (%2), and so is this one. If you join them, ALL devices of both groups share EVERYTHING: mail, passwords, calendars, contacts and files. This cannot be undone.").arg(page.p.device || "").arg(page.p.others || 0)
            }
            Button {
                id: reject
                Layout.fillWidth: true
                Layout.preferredHeight: 96
                highlighted: true
                font.bold: true
                font.pointSize: Application.font.pointSize * 1.8
                text: qsTr("REJECT")
                onClicked: window.ask("pair.answer", { yes: false })
            }
            CheckBox { id: sure; Layout.fillWidth: true; text: qsTr("Both groups are mine") }
            Button {
                Layout.alignment: Qt.AlignRight
                flat: true
                enabled: sure.checked
                text: qsTr("Join the groups")
                onClicked: window.ask("pair.answer", { yes: true })
            }
        }

        // Another person.
        ColumnLayout {
            visible: page.p.phase === "ask" && page.withFriend
            Layout.fillWidth: true
            Layout.margins: 16
            spacing: 16
            Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: qsTr("Connect with %1?").arg(page.p.device || "") }
            Note { Layout.fillWidth: true; text: qsTr("They get your card and are added to your address book. Your devices then connect directly, which lets you talk and share. They get none of your files, calendars or contacts.") }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Anyone can use any name. Agree only if you know that this code came from them.") }
            RowLayout {
                Button { Layout.fillWidth: true; text: qsTr("No"); onClicked: window.ask("pair.answer", { yes: false }) }
                Button { Layout.fillWidth: true; highlighted: true; text: qsTr("Connect"); onClicked: window.ask("pair.answer", { yes: true }) }
            }
        }

        // The end.
        ColumnLayout {
            visible: page.p.phase === "done" || page.p.phase === "failed"
            Layout.fillWidth: true
            Layout.margins: 24
            spacing: 16
            Note {
                Layout.fillWidth: true
                horizontalAlignment: Text.AlignHCenter
                textFormat: Text.PlainText
                text: page.p.phase !== "done" ? (page.withFriend ? qsTr("Not connected: %1") : qsTr("Not paired: %1")).arg(page.p.text || "") : (page.withFriend ? qsTr("Connected with %1.") : qsTr("Paired with %1. Your files are being synced.")).arg(page.p.device)
            }
            Button { Layout.alignment: Qt.AlignHCenter; text: qsTr("Close"); onClicked: window.back() }
        }
    }
}
