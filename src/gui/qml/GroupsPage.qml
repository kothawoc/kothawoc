import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// The user's groups, and those that friends have.
ScrollView {
    id: page
    readonly property string title: qsTr("Groups")
    readonly property var mine: core.state.groups || []
    readonly property var others: found.filter(g => !mine.some(m => m.id === g.id))
    property var found: []
    property bool looking: true
    contentWidth: availableWidth

    function look() {
        looking = true
        core.call("group.browse", {}, r => { found = r || []; looking = false })
    }
    Component.onCompleted: look()

    component Row: Card {
        id: row
        required property var modelData
        Layout.leftMargin: 12
        Layout.rightMargin: 12
        RowLayout {
            ColumnLayout {
                Layout.fillWidth: true
                spacing: 0
                Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: row.modelData.title + (row.modelData.unread ? " (" + row.modelData.unread + ")" : "") }
                Note {
                    Layout.fillWidth: true
                    minor: true
                    textFormat: Text.PlainText
                    text: (row.modelData.mine ? qsTr("Yours") : qsTr("By %1").arg(row.modelData.ownerName)) + "  \u00b7  "
                        + (row.modelData.removed ? qsTr("removed by its owner") : !row.modelData.known ? qsTr("not on this device") : row.modelData.kind === "private" ? qsTr("private") : qsTr("public"))
                        + (row.modelData.at.length ? "  \u00b7  " + qsTr("at %1").arg(row.modelData.at.join(", ")) : "")
                }
            }
            Button { text: qsTr("Open"); Accessible.name: qsTr("Open %1").arg(row.modelData.title); onClicked: window.group(row.modelData) }
        }
    }

    ColumnLayout {
        width: page.availableWidth
        spacing: 12
        RowLayout {
            Layout.margins: 12
            Layout.bottomMargin: 0
            Button { Layout.fillWidth: true; text: qsTr("Make a group"); enabled: (core.state.me || {}).confirmed === true; onClicked: window.editGroup(null) }
            Button { Layout.fillWidth: true; text: qsTr("Look again"); enabled: !page.looking; onClicked: page.look() }
        }
        Note { Layout.leftMargin: 16; font.bold: true; visible: page.mine.length > 0; text: qsTr("My groups") }
        Repeater { model: page.mine; Row {} }
        Note { Layout.leftMargin: 16; font.bold: true; text: qsTr("At friends and on my other devices") }
        BusyIndicator { Layout.alignment: Qt.AlignHCenter; running: page.looking; visible: running }
        Note { Layout.fillWidth: true; Layout.margins: 16; minor: true; visible: !page.looking && page.others.length === 0; text: qsTr("There are no others on the devices that are connected now.") }
        Repeater { model: page.others; Row {} }
        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            id: room
            readonly property var space: core.state.groupSpace || ({ used: 0, most: 1000 })
            Note { font.bold: true; text: qsTr("Space on this device") }
            ComboBox {
                readonly property var sizes: { const l = [100, 1000, 5000, 20000], now = room.space.most; return l.indexOf(now) < 0 ? l.concat([now]) : l }
                Layout.fillWidth: true
                Accessible.name: qsTr("Space for posts")
                model: sizes.map(n => n < 1000 ? qsTr("%1 MB").arg(n) : qsTr("%1 GB").arg(n / 1000))
                currentIndex: sizes.indexOf(room.space.most)
                onActivated: i => { window.ask("group.space", { larger: sizes[i] }); currentIndex = Qt.binding(() => sizes.indexOf(room.space.most)) }
            }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("The posts take %1 MB now. When there is no more room, the oldest are deleted here.").arg(room.space.used) }
        }
        Item { Layout.preferredHeight: 1 }
    }
}
