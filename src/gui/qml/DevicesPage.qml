import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: page
    contentWidth: availableWidth
    readonly property var s: core.state

    function how(via) {
        if (via.length === 0)
            return qsTr("Not connected")
        if (via.indexOf("lan") >= 0 || via.indexOf("tcp") >= 0)
            return qsTr("Connected on the local network")
        return qsTr("Connected through Tor")
    }

    ColumnLayout {
        width: page.availableWidth
        spacing: 12

        Card {
            Layout.margins: 12
            Layout.bottomMargin: 0
            visible: page.s.removed === true
            Note {
                Layout.fillWidth: true
                font.bold: true
                text: qsTr("Another of your devices has removed this one from the group. Pair it again to use it.")
            }
        }

        Card {
            Layout.margins: 12
            Layout.bottomMargin: 0
            visible: page.s.space !== undefined && page.s.space.low
            Note {
                Layout.fillWidth: true
                font.bold: true
                text: qsTr("Storage is nearly full. Large files are not fetched until there is more space. Settings can leave out folders or large files on this device.")
            }
        }

        Card {
            Layout.margins: 12
            Layout.bottomMargin: 0
            visible: page.s.useTor === true && page.s.tor.ready !== true
            Note {
                Layout.fillWidth: true
                text: page.s.tor && page.s.tor.problem ? qsTr("Tor: %1").arg(page.s.tor.problem)
                                                       : qsTr("Connecting to Tor. Until then only devices on the same network can be reached.")
            }
            ProgressBar {
                Layout.fillWidth: true
                from: 0; to: 100
                value: page.s.tor ? page.s.tor.percent : 0
            }
        }

        Note {
            Layout.fillWidth: true
            Layout.margins: 24
            horizontalAlignment: Text.AlignHCenter
            visible: page.s.devices !== undefined && page.s.devices.length === 0
            text: qsTr("No other devices yet.\n\nInstall PersonalSync on another device of yours. Show the code on one of them and read it with the other.")
        }

        Item { visible: page.s.devices !== undefined && page.s.devices.length > 0 }
        Repeater {
            model: page.s.devices
            Card {
                id: card
                required property var modelData
                readonly property bool linked: modelData.via.length > 0
                Layout.leftMargin: 12
                Layout.rightMargin: 12
                DropArea {
                    parent: card
                    anchors.fill: parent
                    enabled: core.desktop && card.linked
                    onEntered: drag => drag.accepted = drag.hasUrls
                    onDropped: drop => { drop.acceptProposedAction(); core.sendFiles(card.modelData.id, drop.urls) }
                    Rectangle { anchors.fill: parent; visible: parent.containsDrag; color: "transparent"; border.width: 2; border.color: "#2e9e6b" }
                }
                RowLayout {
                    Layout.fillWidth: true
                    Rectangle {
                        implicitWidth: 12; implicitHeight: 12; radius: 6
                        color: card.modelData.via.length > 0 ? "#2e9e6b" : "#999999"
                    }
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 0
                        Note { Layout.fillWidth: true; font.bold: true; text: card.modelData.name; textFormat: Text.PlainText }
                        Note { Layout.fillWidth: true; minor: true; text: page.how(card.modelData.via) }
                    }
                    ToolButton {
                        text: "\u22ee"
                        Accessible.name: qsTr("More about %1").arg(card.modelData.name)
                        onClicked: { about.device = card.modelData; note.clear(); about.open() }
                    }
                }
                ColumnLayout {
                    id: phone
                    readonly property var now: card.modelData.phone || { phase: "" }
                    readonly property string who: now.name || now.number || qsTr("Unknown number")
                    visible: now.phase !== ""
                    function tell(action) { window.ask("call.do", { id: card.modelData.id, action: action }) }
                    Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: phone.now.phase === "ringing" ? qsTr("%1 is calling").arg(phone.who) : qsTr("On the phone: %1").arg(phone.who) }
                    Note { Layout.fillWidth: true; minor: true; text: qsTr("You speak on the phone itself.") }
                    RowLayout {
                        Button { visible: phone.now.phase === "ringing"; text: qsTr("Answer"); onClicked: phone.tell("answer") }
                        Button { visible: phone.now.phase === "ringing"; text: qsTr("Reject"); onClicked: phone.tell("reject") }
                        Button { visible: phone.now.phase === "ringing"; text: qsTr("Mute"); onClicked: phone.tell("mute") }
                        Button { visible: phone.now.phase === "active"; text: qsTr("Hang up"); onClicked: phone.tell("end") }
                    }
                }
                RowLayout {
                    visible: card.modelData.controls === true
                    Note { Layout.fillWidth: true; font.bold: true; text: qsTr("It controls this computer now.") }
                    Button { text: qsTr("Stop"); onClicked: window.ask("control.stop", { id: card.modelData.id }) }
                }
                Flow {
                    Layout.fillWidth: true
                    spacing: 6
                    visible: card.linked
                    Button { text: qsTr("Send files"); Accessible.name: qsTr("Send files to %1").arg(card.modelData.name); onClicked: core.pickFiles(card.modelData.id) }
                    Button {
                        visible: !!card.modelData.clipboard
                        text: qsTr("Send clipboard")
                        Accessible.name: qsTr("Send the clipboard to %1").arg(card.modelData.name)
                        onClicked: window.ask("clipboard.send", { id: card.modelData.id, text: core.pasted() }, () => window.say(qsTr("Sent")))
                    }
                    Button { text: qsTr("Remote control"); Accessible.name: qsTr("Control %1").arg(card.modelData.name); onClicked: window.control(card.modelData) }
                }
            }
        }

        Repeater {
            model: page.s.transfers
            Card {
                id: file
                required property var modelData
                Layout.leftMargin: 12
                Layout.rightMargin: 12
                Note { Layout.fillWidth: true; textFormat: Text.PlainText; wrapMode: Text.WrapAnywhere; text: (file.modelData.out ? qsTr("Sending %1 to %2") : qsTr("Receiving %1 from %2")).arg(file.modelData.name).arg(file.modelData.device) }
                ProgressBar { Layout.fillWidth: true; from: 0; to: Math.max(1, file.modelData.size); value: file.modelData.done }
            }
        }

        RowLayout {
            Layout.margins: 12
            Layout.fillWidth: true
            Button { Layout.fillWidth: true; text: qsTr("Show code"); onClicked: window.pair("show") }
            Button { Layout.fillWidth: true; text: qsTr("Read code"); onClicked: window.pair("read") }
        }
    }

    Dialog {
        id: about
        property var device: ({})
        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(parent.width - 32, 440)
        modal: true
        title: device.name || ""
        ColumnLayout {
            anchors.fill: parent
            spacing: 12
            Note { Layout.fillWidth: true; minor: true; text: about.device.fingerprint || ""; wrapMode: Text.WrapAnywhere }
            RowLayout {
                TextField { id: note; Layout.fillWidth: true; maximumLength: 200; placeholderText: qsTr("Show a message there"); onAccepted: send.clicked() }
                Button {
                    id: send
                    text: qsTr("Send")
                    enabled: note.text.trim() !== ""
                    onClicked: window.ask("notify", { id: about.device.id, title: note.text }, r => {
                        if (r[0].later)
                            window.say(qsTr("%1 is not connected. It is shown there if it connects within 3 days.").arg(r[0].device))
                        if (r[0].problem)
                            window.say(qsTr("Not shown on %1: %2").arg(r[0].device).arg(r[0].problem))
                        else
                            note.clear()
                    })
                }
            }
            CheckBox {
                Layout.fillWidth: true
                text: qsTr("Show its notifications here")
                checked: about.device.muted !== true
                onToggled: window.ask("mute", { id: about.device.id, yes: !checked })
            }
            RowLayout {
                visible: !!about.device.phone
                TextField { id: number; Layout.fillWidth: true; placeholderText: qsTr("Call a number with this phone"); inputMethodHints: Qt.ImhDialableCharactersOnly; Accessible.name: placeholderText; onAccepted: dial.clicked() }
                Button { id: dial; text: qsTr("Call"); enabled: number.text !== ""; onClicked: window.ask("call.do", { id: about.device.id, action: "dial", number: number.text }, () => { number.text = ""; about.close() }) }
            }
            CheckBox {
                visible: core.state.hasCalls === true
                Layout.fillWidth: true
                text: qsTr("Let it see and make calls with this phone")
                checked: about.device.mayCall === true
                onToggled: {
                    window.ask("calls.allow", { id: about.device.id, yes: checked })
                    if (checked)
                        core.askForCalls()
                }
            }
            Note { visible: core.state.hasCalls === true; Layout.fillWidth: true; minor: true; text: qsTr("It shows who is calling, and can answer, reject and make calls. You speak on this phone.") }
            CheckBox {
                visible: core.desktop
                Layout.fillWidth: true
                text: qsTr("Let it control this computer")
                checked: about.device.mayControl === true
                onToggled: window.ask("control.allow", { id: about.device.id, yes: checked })
            }
            Note { visible: core.desktop; Layout.fillWidth: true; minor: true; text: qsTr("It can then use the pointer and keyboard, as if somebody sat here. Your desktop may also ask, the first time.") }
            Label { visible: core.state.canShare === true; text: qsTr("Use this mouse and keyboard there too") }
            ComboBox {
                visible: core.state.canShare === true
                Layout.fillWidth: true
                Accessible.name: qsTr("Where its screen is")
                readonly property var sides: ["", "left", "right", "above", "below"]
                model: [qsTr("No"), qsTr("Its screen is to the left"), qsTr("Its screen is to the right"), qsTr("Its screen is above"), qsTr("Its screen is below")]
                currentIndex: Math.max(0, sides.indexOf(about.device.side || ""))
                onActivated: i => window.ask("share", { id: about.device.id, side: sides[i] })
            }
            Note { visible: core.state.canShare === true; Layout.fillWidth: true; minor: true; text: qsTr("Push the pointer over that edge of the screen to go there. That computer has to let this one control it. If the pointer is stuck, press Super+Shift+Esc.") }
            Note { visible: text !== ""; Layout.fillWidth: true; textFormat: Text.PlainText; text: core.state.canShare === true && core.state.shareProblem ? qsTr("It does not work now: %1. Choose the side again to retry.").arg(core.state.shareProblem) : "" }
            CheckBox {
                Layout.fillWidth: true
                text: qsTr("Share the clipboard with it")
                checked: about.device.clipboard === true
                onToggled: window.ask("clipboard.share", { id: about.device.id, yes: checked })
            }
            Note {
                Layout.fillWidth: true
                minor: true
                text: core.desktop ? qsTr("Switch this on at both devices. Text that you copy here then goes there at once, and the other way round. A phone sends its clipboard only with a button.")
                                   : qsTr("Switch this on at both devices. Text that you copy there then comes here at once. Android does not let this app see what you copy on the phone, so use \"Send clipboard\" for that.")
            }
            Note {
                Layout.fillWidth: true
                text: qsTr("If you remove it, none of your devices will connect to it any longer. It keeps the files that it already has.")
            }
        }
        footer: DialogButtonBox {
            Button { text: qsTr("Close"); DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
            Button {
                text: qsTr("Remove device")
                DialogButtonBox.buttonRole: DialogButtonBox.DestructiveRole
                onClicked: { window.ask("device.remove", { id: about.device.id }); about.close() }
            }
        }
    }
}
