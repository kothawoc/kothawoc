import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// Files that can be brought back.
ScrollView {
    id: page
    readonly property string title: qsTr("Deleted and changed files")
    property var items: []
    property var older: []
    property int most: 100
    property bool loading: true
    contentWidth: availableWidth
    Component.onCompleted: core.call("deleted", {}, (r, error) => {
        loading = false
        if (error)
            window.say(error)
        items = r || []
        findOlder()
    })
    function findOlder() {
        core.call("versions", {}, (r, error) => older = r || [])
    }
    readonly property var found: older.filter(v => v.path.toLowerCase().includes(search.text.toLowerCase()))

    function size(b) {
        return b >= 1e9 ? qsTr("%1 GB").arg((b / 1e9).toFixed(1)) : b >= 1e6 ? qsTr("%1 MB").arg((b / 1e6).toFixed(1)) : qsTr("%1 kB").arg(Math.ceil(b / 1000))
    }

    ColumnLayout {
        width: page.availableWidth
        spacing: 12
        Card {
            Layout.margins: 12
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Files that were deleted on one device are kept by the others for up to 30 days, if there is enough space.") }
            BusyIndicator { Layout.alignment: Qt.AlignHCenter; visible: page.loading; running: visible }
            Note { Layout.fillWidth: true; visible: !page.loading && page.items.length === 0; text: qsTr("There are none here or on a connected device.") }
            Repeater {
                model: page.items.slice(0, page.most)
                RowLayout {
                    id: row
                    required property var modelData
                    property bool back: false
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 0
                        Note { Layout.fillWidth: true; textFormat: Text.PlainText; wrapMode: Text.Wrap; text: row.modelData.path }
                        Note { Layout.fillWidth: true; minor: true; text: qsTr("%1, %2").arg(new Date(row.modelData.time).toLocaleString(Qt.locale(), Locale.ShortFormat)).arg(page.size(row.modelData.size)) }
                    }
                    Button {
                        text: row.back ? qsTr("Is back") : qsTr("Bring back")
                        enabled: !row.back
                        onClicked: window.ask("restore", { name: row.modelData.path }, () => row.back = true)
                    }
                }
            }
            Button { visible: page.items.length > page.most; text: qsTr("Show more"); onClicked: page.most += 200 }
        }
        Card {
            Layout.margins: 12
            Layout.topMargin: 0
            Note { font.bold: true; text: qsTr("Earlier versions") }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("When a changed file comes from another device, what was there before is kept for up to 30 days, at most every ten minutes. If you bring one back, what is there now is kept as well.") }
            TextField { id: search; Layout.fillWidth: true; visible: page.older.length > 5; placeholderText: qsTr("Search"); Accessible.name: placeholderText }
            Note { Layout.fillWidth: true; visible: !page.loading && page.older.length === 0; text: qsTr("There are none here or on a connected device.") }
            Repeater {
                model: page.found.slice(0, page.most)
                RowLayout {
                    id: old
                    required property var modelData
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 0
                        Note { Layout.fillWidth: true; textFormat: Text.PlainText; wrapMode: Text.Wrap; text: old.modelData.path }
                        Note { Layout.fillWidth: true; minor: true; textFormat: Text.PlainText; text: qsTr("until %1, %2, on %3").arg(new Date(old.modelData.time).toLocaleString(Qt.locale(), Locale.ShortFormat)).arg(page.size(old.modelData.size)).arg(old.modelData.name) }
                    }
                    Button {
                        text: qsTr("Bring back")
                        Accessible.name: qsTr("Bring back this version of %1").arg(old.modelData.path)
                        onClicked: window.ask("version.restore", { version: old.modelData }, () => { window.say(qsTr("It is back.")); page.findOlder() })
                    }
                }
            }
            Button { visible: page.found.length > page.most; text: qsTr("Show more"); onClicked: page.most += 200 }
        }
    }
}
