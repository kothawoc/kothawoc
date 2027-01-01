import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// The notifications of the apps on a phone.
ScrollView {
    id: page
    property var device: ({})
    readonly property string title: device.name || ""
    readonly property var now: (core.state.devices || []).find(d => d.id === device.id) || {}
    readonly property var notes: now.notes || []
    contentWidth: availableWidth

    ColumnLayout {
        width: page.availableWidth
        spacing: 12
        Item { Layout.preferredHeight: 1 }
        Note {
            visible: page.notes.length === 0
            Layout.fillWidth: true
            Layout.margins: 16
            text: page.now.mirrors ? qsTr("There are none now.") : qsTr("That phone is not connected, or does not show them here any more.")
        }
        Repeater {
            // By key, so that an answer being typed stays when others come and go.
            model: page.notes.map(n => n.key)
            Card {
                id: item
                required property string modelData
                readonly property var note: page.notes.find(n => n.key === modelData) || ({})
                Layout.fillWidth: true
                Layout.leftMargin: 12
                Layout.rightMargin: 12
                Note { Layout.fillWidth: true; minor: true; textFormat: Text.PlainText; text: item.note.app + "  \u00b7  " + new Date(item.note.time).toLocaleTimeString(Qt.locale(), Locale.ShortFormat) }
                Note { Layout.fillWidth: true; visible: text !== ""; font.bold: true; textFormat: Text.PlainText; text: item.note.title || "" }
                Note { Layout.fillWidth: true; visible: text !== ""; textFormat: Text.PlainText; text: item.note.text || "" }
                Thumb { side: 160; Layout.preferredWidth: side; Layout.preferredHeight: implicitWidth > 0 ? side * Math.min(1, implicitHeight / implicitWidth) : side; device: page.device.id || ""; key: item.note.picture || ""; Accessible.name: qsTr("Picture") }
                RowLayout {
                    visible: item.note.canReply === true
                    TextField {
                        id: answer
                        Layout.fillWidth: true
                        placeholderText: qsTr("Answer")
                        Accessible.name: placeholderText
                        onAccepted: if (text !== "") window.ask("mirror.reply", { id: page.device.id, key: item.modelData, text: text }, () => { text = ""; window.say(qsTr("Sent")) })
                    }
                    Button { enabled: answer.text !== ""; text: qsTr("Send"); onClicked: answer.accepted() }
                }
                Flow {
                    Layout.fillWidth: true
                    spacing: 6
                    Button { text: qsTr("Dismiss"); onClicked: window.ask("mirror.dismiss", { id: page.device.id, key: item.modelData }) }
                    Repeater {
                        model: (item.note.buttons || []).filter(b => b)
                        Button { required property string modelData; text: window.plain(modelData); onClicked: window.ask("mirror.press", { id: page.device.id, key: item.modelData, text: modelData }) }
                    }
                }
            }
        }
        Item { Layout.preferredHeight: 1 }
    }
}
