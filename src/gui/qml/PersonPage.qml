import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// Somebody in the address book.
ScrollView {
    id: page
    property string personId
    readonly property var person: (core.state.people || []).find(p => p.id === personId) || ({ devices: [] })
    readonly property string title: person.name || ""
    contentWidth: availableWidth
    onPersonChanged: if (!person.id && core.state.people) window.back()

    function first(id) {
        const l = page.person.devices.map(d => d.id).filter(d => d !== id)
        window.ask("person.order", { id: page.personId, list: [id].concat(l) })
    }

    ColumnLayout {
        width: page.availableWidth
        spacing: 12

        Card {
            Layout.margins: 12
            Layout.bottomMargin: 0
            CheckBox {
                Layout.fillWidth: true
                text: qsTr("Connect directly")
                checked: page.person.trusted === true
                onToggled: { window.ask("person.trust", { id: page.personId, yes: checked }); checked = Qt.binding(() => page.person.trusted === true) }
            }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Your devices connect once %1 has ticked this for you as well. It gives no access to your files, calendars or anything else.").arg(page.title); textFormat: Text.PlainText }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            CheckBox {
                Layout.fillWidth: true
                text: qsTr("Do not show their posts in groups")
                checked: page.person.ignored === true
                onToggled: { window.ask("person.ignore", { id: page.personId, yes: checked }); checked = Qt.binding(() => page.person.ignored === true) }
            }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("They do not hear of it, and others still see the posts.") }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("Devices") }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("They are tried in this order. One that is always on should be the first.") }
            Repeater {
                model: page.person.devices
                RowLayout {
                    id: row
                    required property var modelData
                    required property int index
                    Rectangle { implicitWidth: 10; implicitHeight: 10; radius: 5; color: row.modelData.linked ? "#2e9e6b" : "#999999" }
                    Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: row.modelData.name || qsTr("Device") }
                    Button { visible: row.index > 0; flat: true; text: qsTr("Try first"); onClicked: page.first(row.modelData.id) }
                }
            }
        }
    }
}
