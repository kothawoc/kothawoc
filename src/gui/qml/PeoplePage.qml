import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// The user, and those who may connect.
ScrollView {
    id: page
    contentWidth: availableWidth
    readonly property var me: core.state.me || ({ id: "", name: "", devices: [], requests: [], fields: [] })
    readonly property var people: core.state.people || []

    readonly property var writers: core.state.writers || []

    function how(f) {
        if (f.linked)
            return qsTr("Connected")
        if (!f.trusted)
            return qsTr("In the address book, not connected directly")
        return f.met ? qsTr("Not online") : qsTr("Waiting until they add you too")
    }

    ColumnLayout {
        width: page.availableWidth
        spacing: 12

        Card {
            visible: page.me.id === ""
            Layout.margins: 12
            Layout.bottomMargin: 0
            Note { Layout.fillWidth: true; font.bold: true; text: qsTr("Connect with other people") }
            Note { Layout.fillWidth: true; text: qsTr("Make a card for yourself first. Others know you by it, on all your devices. They see this name:") }
            TextField { id: name; Layout.fillWidth: true; maximumLength: 40; placeholderText: qsTr("Your name"); Accessible.name: placeholderText; onAccepted: make.clicked() }
            Button { id: make; text: qsTr("Make my card"); enabled: name.text.trim() !== ""; onClicked: window.ask("me.create", { name: name.text }) }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("If one of your other devices has a card already, connect this one with it instead, under Devices.") }
        }

        Repeater {
            model: page.me.requests
            Card {
                id: question
                required property var modelData
                Layout.leftMargin: 12
                Layout.rightMargin: 12
                Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: (question.modelData.remove ? qsTr("Remove \"%1\" from your devices?") : qsTr("Is \"%1\" your device?")).arg(question.modelData.name) }
                Note { Layout.fillWidth: true; minor: true; textFormat: Text.PlainText; text: question.modelData.remove ? qsTr("%1 asks for that.").arg(question.modelData.by) : qsTr("%1 was connected with it. If you agree, it gets everything that your devices share.").arg(question.modelData.by) }
                RowLayout {
                    Button { text: qsTr("No"); onClicked: window.ask("me.answer", { id: question.modelData.id }) }
                    Button { text: qsTr("Yes"); onClicked: window.ask("me.answer", { id: question.modelData.id, yes: true }) }
                }
            }
        }

        Repeater {
            model: core.state.asked || []
            Card {
                id: asks
                required property var modelData
                Layout.leftMargin: 12
                Layout.rightMargin: 12
                Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: qsTr("%1 wants to connect").arg(asks.modelData.name) }
                Note { Layout.fillWidth: true; visible: text !== ""; textFormat: Text.PlainText; text: asks.modelData.text }
                Note { Layout.fillWidth: true; minor: true; text: qsTr("They have read a post of yours, and asked through friends. Anyone can use any name. If you agree, they get your card, and your devices connect directly. They get none of your files, calendars or contacts.") }
                RowLayout {
                    Button { text: qsTr("No"); onClicked: window.ask("person.answer", { id: asks.modelData.id }) }
                    Button { text: qsTr("Connect"); onClicked: window.ask("person.answer", { id: asks.modelData.id, yes: true }) }
                }
            }
        }

        Card {
            visible: page.me.id !== ""
            Layout.margins: 12
            Layout.bottomMargin: 0
            RowLayout {
                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: 0
                    Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: page.me.name }
                    Note { Layout.fillWidth: true; minor: true; text: page.me.confirmed ? (page.me.devices.length === 1 ? qsTr("You, on this device") : qsTr("You, on %1 devices").arg(page.me.devices.length)) : qsTr("This device still has to be confirmed on another one of yours") }
                }
                ToolButton { text: "\u22ee"; Accessible.name: qsTr("My card"); onClicked: window.myCard() }
            }
        }

        Note {
            Layout.fillWidth: true
            Layout.margins: 24
            horizontalAlignment: Text.AlignHCenter
            visible: page.me.id !== "" && page.people.length === 0 && page.writers.length === 0
            text: qsTr("Nobody else yet.\n\nShow your code to a friend who has this app, or read theirs. Both of you are asked before anything is connected.")
        }

        Repeater {
            model: page.people
            Card {
                id: card
                required property var modelData
                Layout.leftMargin: 12
                Layout.rightMargin: 12
                RowLayout {
                    Rectangle { implicitWidth: 12; implicitHeight: 12; radius: 6; color: card.modelData.linked ? "#2e9e6b" : "#999999" }
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 0
                        Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: card.modelData.name }
                        Note { Layout.fillWidth: true; minor: true; text: page.how(card.modelData) }
                        Note {
                            readonly property var last: card.modelData.last
                            Layout.fillWidth: true
                            visible: !!last
                            wrapMode: Text.NoWrap
                            elide: Text.ElideRight
                            textFormat: Text.PlainText
                            font.bold: card.modelData.unread > 0
                            text: last ? (last.mine ? qsTr("You: %1").arg(last.text) : last.text) : ""
                        }
                    }
                    Button {
                        visible: card.modelData.trusted || !!card.modelData.last
                        text: card.modelData.unread > 0 ? qsTr("Talk (%1)").arg(card.modelData.unread) : qsTr("Talk")
                        Accessible.name: qsTr("Talk to %1").arg(card.modelData.name)
                        onClicked: window.talk(card.modelData)
                    }
                    ToolButton { text: "\u22ee"; Accessible.name: qsTr("More about %1").arg(card.modelData.name); onClicked: window.person(card.modelData) }
                }
            }
        }

        Note { Layout.leftMargin: 12; Layout.topMargin: 6; visible: page.writers.length > 0; font.bold: true; text: qsTr("Known from mail") }
        Repeater {
            model: page.writers
            Card {
                id: writer
                required property var modelData
                Layout.leftMargin: 12
                Layout.rightMargin: 12
                Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: writer.modelData.contact || writer.modelData.name || writer.modelData.address }
                Note { Layout.fillWidth: true; minor: true; textFormat: Text.PlainText; text: writer.modelData.address }
                Note {
                    Layout.fillWidth: true
                    textFormat: Text.PlainText
                    color: writer.modelData.wrong || writer.modelData.several ? window.bad : palette.text
                    text: writer.modelData.wrong ? qsTr("\u26a0 Mail with this address was signed by somebody else than the person you know. It may be a forgery, or they started anew. Ask them in another way.")
                        : writer.modelData.several ? qsTr("\u26a0 Different people have signed mail with this address. At most one of them is right. Ask them in another way.")
                        : qsTr("They write mail with this app. That does not prove who they are. If you add them and both of you tick \"Connect directly\", your devices connect.")
                }
                RowLayout {
                    Button { text: qsTr("Forget"); onClicked: window.ask("person.meet", { id: writer.modelData.id, key: writer.modelData.address }) }
                    Button { visible: !writer.modelData.wrong; text: qsTr("Add"); onClicked: window.ask("person.meet", { id: writer.modelData.id, key: writer.modelData.address, yes: true }) }
                }
            }
        }

        RowLayout {
            Layout.margins: 12
            visible: page.me.confirmed === true
            Button { Layout.fillWidth: true; text: qsTr("Show code"); onClicked: window.pair("show", true) }
            Button { Layout.fillWidth: true; text: qsTr("Read code"); onClicked: window.pair("read", true) }
        }
    }
}
