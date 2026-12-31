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

    property var collections: []
    function load() {
        core.call("collections", { kind: "calendars" }, a => core.call("collections", { kind: "contacts" }, b => {
            collections = (a || []).concat(b || []).filter(c => !c.level || c.level === "ended")
        }))
    }
    Component.onCompleted: load()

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
            visible: page.person.trusted === true
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("What you share") }
            Note { Layout.fillWidth: true; minor: true; textFormat: Text.PlainText; text: qsTr("%1 can keep a copy of what they see. If you stop, they get nothing new, but what they have stays with them.").arg(page.title) }
            Repeater {
                model: page.collections
                RowLayout {
                    id: give
                    required property var modelData
                    readonly property bool calendar: modelData.id.startsWith("calendars/")
                    readonly property var levels: calendar ? ["", "busy", "read", "full"] : ["", "read", "full"]
                    readonly property int level: Math.max(0, levels.indexOf((page.person.gives || {})[modelData.id] || ""))
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 0
                        Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: give.modelData.name }
                        Note { minor: true; text: give.calendar ? qsTr("Calendar") : qsTr("Address book") }
                    }
                    ComboBox {
                        Layout.preferredWidth: 190
                        Accessible.name: qsTr("How %1 is shared").arg(give.modelData.name)
                        model: give.calendar ? [qsTr("Not shared"), qsTr("Only when I am busy"), qsTr("To read"), qsTr("To read and change")] : [qsTr("Not shared"), qsTr("To read"), qsTr("To read and change")]
                        currentIndex: give.level
                        onActivated: i => { window.ask("person.share", { id: page.personId, folder: give.modelData.id, kind: give.levels[i] }); currentIndex = Qt.binding(() => give.level) }
                    }
                }
            }
        }

        Card {
            visible: (page.person.gets || []).length > 0
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("What they share with you") }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Those with a tick are among your calendars and address books, on all your devices.") }
            Repeater {
                model: page.person.gets || []
                CheckBox {
                    id: got
                    required property var modelData
                    Layout.fillWidth: true
                    text: modelData.name + " \u2013 " + ({ busy: qsTr("only when they are busy"), read: qsTr("to read"), full: qsTr("to read and change"), ended: qsTr("no longer shared") })[modelData.level]
                    checked: modelData.shown
                    onToggled: { window.ask("person.show", { id: page.personId, key: modelData.id, yes: checked }); checked = Qt.binding(() => got.modelData.shown) }
                }
            }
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
