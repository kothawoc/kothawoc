import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// The user's own card and devices.
ScrollView {
    id: page
    readonly property string title: qsTr("My card")
    readonly property var me: core.state.me || ({ id: "", name: "", devices: [], fields: [] })
    // Only when it has changed, as each change of the state would undo what is typed.
    readonly property string known: me.name
    onKnownChanged: name.text = known
    readonly property var names: ({ PHOTO: qsTr("Picture"), NICKNAME: qsTr("Nickname"), TEL: qsTr("Telephone numbers"), EMAIL: qsTr("Mail addresses"), ADR: qsTr("Addresses"), BDAY: qsTr("Birthday"), URL: qsTr("Web pages"), ORG: qsTr("Organisation"), NOTE: qsTr("Notes") })
    property string backup: ""
    contentWidth: availableWidth

    function show(field, yes) {
        const l = page.me.fields.filter(f => f !== field)
        window.ask("me.fields", { list: yes ? l.concat([field]) : l })
    }

    ColumnLayout {
        width: page.availableWidth
        spacing: 12

        Card {
            Layout.margins: 12
            Layout.bottomMargin: 0
            Note { font.bold: true; text: qsTr("Name") }
            RowLayout {
                TextField { id: name; Layout.fillWidth: true; maximumLength: 40; Accessible.name: qsTr("Name") }
                Button { text: qsTr("Rename"); enabled: name.text.trim() !== "" && name.text !== page.me.name; onClicked: window.ask("me.rename", { name: name.text }) }
            }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("The rest of the card is a contact in your address book. Any address book program can change it.") }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("My devices") }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Others try them in this order. Those that are ticked can add devices to your card and remove lost ones. Choose two that you keep safe.") }
            Repeater {
                model: page.me.devices
                RowLayout {
                    id: row
                    required property var modelData
                    required property int index
                    CheckBox {
                        id: key
                        Layout.fillWidth: true
                        text: window.plain(row.modelData.name)
                        checked: row.modelData.hasKey
                        enabled: page.me.hasKey && row.modelData.linked
                        Accessible.name: qsTr("%1 can add and remove my devices").arg(row.modelData.name)
                        onToggled: { window.ask("me.key", { id: row.modelData.id, yes: checked }); checked = Qt.binding(() => row.modelData.hasKey) }
                    }
                    Button {
                        visible: row.index > 0
                        flat: true
                        text: qsTr("Try first")
                        onClicked: window.ask("me.order", { list: [row.modelData.id].concat(page.me.devices.map(d => d.id).filter(d => d !== row.modelData.id)) })
                    }
                }
            }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("What others see") }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Your name and the names of your devices. If you like, also what your contact has under:") }
            Repeater {
                model: Object.keys(page.names)
                CheckBox {
                    required property string modelData
                    Layout.fillWidth: true
                    text: page.names[modelData]
                    checked: page.me.fields.indexOf(modelData) >= 0
                    onToggled: { page.show(modelData, checked); checked = Qt.binding(() => page.me.fields.indexOf(modelData) >= 0) }
                }
            }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("Signed mail") }
            CheckBox {
                Layout.fillWidth: true
                text: qsTr("Say in my mail who I am")
                checked: page.me.tells === true
                onToggled: { window.ask("me.mail", { kind: "tell", yes: checked }); checked = Qt.binding(() => page.me.tells === true) }
            }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Others who have this app can then add you without a code. Everybody you write to could see that your devices belong to one person.") }
            CheckBox {
                Layout.fillWidth: true
                text: qsTr("Remember who writes to me")
                checked: page.me.learns === true
                onToggled: { window.ask("me.mail", { kind: "learn", yes: checked }); checked = Qt.binding(() => page.me.learns === true) }
            }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("They are shown under People. Nobody is connected by that.") }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Layout.bottomMargin: 12
            Note { font.bold: true; text: qsTr("Backup") }
            Note { Layout.fillWidth: true; text: qsTr("If all ticked devices are lost, only this code lets you stay the same person for others. Write it down or print it, and keep it safe: whoever has it can pass as you.") }
            Button { visible: page.me.hasKey && page.backup === ""; text: qsTr("Show the backup code"); onClicked: window.ask("me.backup", {}, r => page.backup = r.code) }
            TextArea { Layout.fillWidth: true; visible: page.backup !== ""; readOnly: true; wrapMode: TextEdit.Wrap; font.family: "monospace"; text: page.backup; Accessible.name: qsTr("Backup code") }
            Note { Layout.fillWidth: true; visible: !page.me.hasKey; minor: true; text: qsTr("Enter it here to let this device add and remove your devices:") }
            RowLayout {
                visible: !page.me.hasKey
                TextField { id: code; Layout.fillWidth: true; placeholderText: qsTr("Backup code"); Accessible.name: placeholderText; inputMethodHints: Qt.ImhNoPredictiveText | Qt.ImhSensitiveData }
                Button { text: qsTr("Use"); enabled: code.text.trim() !== ""; onClicked: window.ask("me.restore", { code: code.text }, () => code.clear()) }
            }
        }

        Card {
            visible: page.me.other === true
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Layout.bottomMargin: 12
            Note { Layout.fillWidth: true; font.bold: true; text: qsTr("Another of your devices has a card of its own") }
            Note { Layout.fillWidth: true; text: qsTr("If you made two by mistake, this device can use the other one. People who know you by this one then have to add you again.") }
            CheckBox { id: sure; Layout.fillWidth: true; text: qsTr("I made both cards") }
            Button { enabled: sure.checked; text: qsTr("Use the other card here"); onClicked: window.ask("me.leave", {}, () => { sure.checked = false; window.back() }) }
        }
    }
}
