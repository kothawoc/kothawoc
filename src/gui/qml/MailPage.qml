import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: page
    contentWidth: availableWidth
    property var outbox: []
    property var mails: []
    property var accounts: []
    property var sent: []

    function load() {
        if (!visible)
            return
        core.call("outbox", {}, r => { if (r) outbox = r })
        core.call("mail", {}, r => { if (r) mails = r })
        core.call("accounts", {}, r => { if (r) accounts = r })
        core.call("sent", {}, r => { if (r) sent = r })
    }
    onVisibleChanged: load()
    Component.onCompleted: load()
    // Many changes can come at once.
    Timer { id: soon; interval: 400; onTriggered: page.load() }
    Connections { target: core; function onChanged() { if (!soon.running) soon.start() } }

    readonly property var senders: accounts.filter(a => a.send).map(a => a.name)

    ColumnLayout {
        width: page.availableWidth
        spacing: 12

        Note { Layout.margins: 12; Layout.bottomMargin: 0; visible: page.outbox.length > 0; font.bold: true; text: qsTr("Waiting to be sent") }
        Repeater {
            model: page.outbox
            Card {
                id: item
                required property var modelData
                Layout.leftMargin: 12
                Layout.rightMargin: 12
                Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: item.modelData.subject }
                Note { Layout.fillWidth: true; minor: true; textFormat: Text.PlainText; text: qsTr("From %1 to %2").arg(item.modelData.from).arg(item.modelData.to.join(", ")) }
                Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: item.modelData.ask ? qsTr("Held: %1").arg(item.modelData.ask) : item.modelData.text }
                ComboBox {
                    id: account
                    Layout.fillWidth: true
                    visible: item.modelData.ask !== undefined && page.senders.length > 0
                    // The likely ones first. Nothing is chosen for the user.
                    model: item.modelData.likely.concat(page.senders.filter(n => item.modelData.likely.indexOf(n) < 0))
                    currentIndex: -1
                    displayText: currentIndex < 0 ? qsTr("Send with\u2026") : currentText
                }
                Tick { id: always; Layout.fillWidth: true; visible: account.visible; text: qsTr("Always for %1").arg(window.plain(item.modelData.from)) }
                Flow {
                    Layout.fillWidth: true
                    spacing: 6
                    Button {
                        visible: account.visible
                        enabled: account.currentIndex >= 0
                        highlighted: true
                        text: qsTr("Send")
                        onClicked: window.ask("outbox.send", { id: item.modelData.id, account: account.currentText, yes: always.checked }, page.load)
                    }
                    Button {
                        visible: item.modelData.ask !== undefined && page.senders.length === 0
                        highlighted: true
                        text: qsTr("Add account")
                        onClicked: window.addAccount()
                    }
                    Button {
                        visible: item.modelData.take !== undefined
                        text: qsTr("Send from this device")
                        onClicked: { take.id = item.modelData.id; take.device = item.modelData.take; take.open() }
                    }
                    Button { text: qsTr("Do not send"); onClicked: { drop.id = item.modelData.id; drop.open() } }
                }
            }
        }

        RowLayout {
            Layout.margins: 12
            Layout.bottomMargin: 0
            Note { Layout.fillWidth: true; font.bold: true; text: qsTr("Inbox") }
        }
        Note {
            Layout.margins: 12
            Layout.fillWidth: true
            visible: page.mails.length === 0
            text: page.accounts.length === 0 ? qsTr("No mail yet. Add your mail account in the settings.") : qsTr("No mail yet.")
        }
        Repeater {
            model: page.mails
            ColumnLayout {
                id: mail
                required property var modelData
                Layout.fillWidth: true
                Layout.leftMargin: 12
                Layout.rightMargin: 12
                spacing: 2
                RowLayout {
                    Note { Layout.fillWidth: true; wrapMode: Text.NoWrap; elide: Text.ElideRight; font.bold: mail.modelData.unread; textFormat: Text.PlainText; text: mail.modelData.from }
                    Note { minor: true; text: new Date(mail.modelData.time).toLocaleDateString(Qt.locale(), Locale.ShortFormat) }
                }
                Note { Layout.fillWidth: true; wrapMode: Text.NoWrap; elide: Text.ElideRight; textFormat: Text.PlainText; text: mail.modelData.subject || qsTr("(no subject)") }
                Note {
                    Layout.fillWidth: true
                    visible: mail.modelData.signature !== "none"
                    textFormat: Text.PlainText
                    color: ({ known: window.good, changed: window.bad, other: window.bad })[mail.modelData.signature] || palette.text
                    text: ({
                        known: (mail.modelData.direct ? qsTr("\u2713 Straight from %1, unchanged") : qsTr("\u2713 Signed by %1, unchanged")).arg(mail.modelData.by),
                        other: qsTr("\u26a0 Not signed by a device of %1, whose address it has").arg(mail.modelData.by),
                        unknown: qsTr("Signed by a device you do not know: %1").arg(mail.modelData.by),
                        changed: qsTr("\u26a0 Changed after it was signed, or a forgery")
                    })[mail.modelData.signature] || ""
                }
                Rectangle { Layout.fillWidth: true; Layout.topMargin: 6; implicitHeight: 1; color: palette.mid; opacity: 0.4 }
            }
        }
        Note { Layout.leftMargin: 12; Layout.topMargin: 6; visible: page.sent.length > 0; font.bold: true; text: qsTr("Sent lately") }
        Repeater {
            model: page.sent
            ColumnLayout {
                id: gone
                required property var modelData
                Layout.fillWidth: true
                Layout.leftMargin: 12
                Layout.rightMargin: 12
                spacing: 2
                Note { Layout.fillWidth: true; wrapMode: Text.NoWrap; elide: Text.ElideRight; textFormat: Text.PlainText; text: gone.modelData.subject }
                Repeater {
                    model: gone.modelData.ways
                    Note { required property var modelData; Layout.fillWidth: true; minor: true; textFormat: Text.PlainText; text: (modelData.direct ? qsTr("%1: straight to their device") : qsTr("%1: through the mail provider")).arg(modelData.to) }
                }
                Rectangle { Layout.fillWidth: true; Layout.topMargin: 6; implicitHeight: 1; color: palette.mid; opacity: 0.4 }
            }
        }
        Note {
            Layout.margins: 12
            Layout.fillWidth: true
            minor: true
            visible: page.mails.length > 0
            text: qsTr("To read and write mail, use a mail program. The settings show how to connect it.")
        }
    }

    Dialog {
        id: take
        property string id
        property string device
        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(parent.width - 32, 400)
        modal: true
        title: qsTr("Send from this device?")
        ColumnLayout {
            anchors.fill: parent
            Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: qsTr("%1 should send this message, but is not connected. If it has just sent it, the message goes out twice.").arg(take.device) }
        }
        footer: DialogButtonBox {
            Button { text: qsTr("Wait"); DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
            Button { text: qsTr("Send"); DialogButtonBox.buttonRole: DialogButtonBox.AcceptRole }
        }
        onAccepted: window.ask("outbox.take", { id: id }, page.load)
    }

    Dialog {
        id: drop
        property string id
        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(parent.width - 32, 400)
        modal: true
        title: qsTr("Do not send this message?")
        ColumnLayout {
            anchors.fill: parent
            Note { Layout.fillWidth: true; text: qsTr("It is deleted from the outbox on all your devices.") }
        }
        footer: DialogButtonBox {
            Button { text: qsTr("Keep"); DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
            Button { text: qsTr("Delete"); DialogButtonBox.buttonRole: DialogButtonBox.AcceptRole }
        }
        onAccepted: window.ask("outbox.drop", { id: id }, page.load)
    }
}
