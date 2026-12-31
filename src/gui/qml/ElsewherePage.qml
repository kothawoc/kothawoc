import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// What other devices have and this one leaves out.
ScrollView {
    id: page
    property string folder
    readonly property string title: folder || qsTr("Files on other devices")
    property var items: []
    property string problem
    property bool loading: true
    contentWidth: availableWidth

    function load() {
        core.call("elsewhere", { folder: folder }, (r, error) => {
            loading = false
            problem = error
            if (r)
                items = r
        })
    }
    Component.onCompleted: load()

    function size(b) {
        return b >= 1e9 ? qsTr("%1 GB").arg((b / 1e9).toFixed(1)) : b >= 1e6 ? qsTr("%1 MB").arg((b / 1e6).toFixed(1)) : qsTr("%1 kB").arg(Math.ceil(b / 1000))
    }

    ColumnLayout {
        width: page.availableWidth
        spacing: 12
        Card {
            Layout.margins: 12
            Note { Layout.fillWidth: true; minor: true; text: qsTr("These are left out here. What you fetch stays, and is kept the same as on the others.") }
            BusyIndicator { Layout.alignment: Qt.AlignHCenter; visible: page.loading; running: visible }
            Note { Layout.fillWidth: true; visible: text !== ""; textFormat: Text.PlainText; text: page.problem }
            Note { Layout.fillWidth: true; visible: !page.loading && page.problem === "" && page.items.length === 0; text: qsTr("Nothing is left out here.") }
            Repeater {
                model: page.items
                RowLayout {
                    id: row
                    required property var modelData
                    property bool asked: false
                    readonly property string path: (page.folder ? page.folder + "/" : "") + modelData.name
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 0
                        Note { Layout.fillWidth: true; textFormat: Text.PlainText; wrapMode: Text.Wrap; text: row.modelData.name + (row.modelData.folder ? "/" : "") }
                        Note { Layout.fillWidth: true; visible: !!row.modelData.away; minor: true; textFormat: Text.PlainText; text: qsTr("On %1, which is not connected").arg(row.modelData.away || "") }
                        Note {
                            Layout.fillWidth: true
                            minor: true
                            text: row.modelData.folder ? qsTr("%1 files, %2").arg(row.modelData.files).arg(page.size(row.modelData.bytes)) : page.size(row.modelData.bytes)
                        }
                    }
                    Button { visible: row.modelData.folder === true; text: qsTr("Open"); onClicked: window.elsewhere(row.path) }
                    Button {
                        text: row.asked ? qsTr("Coming") : qsTr("Fetch")
                        enabled: !row.asked
                        onClicked: window.ask("skip.want", { name: row.path, yes: true }, () => row.asked = true)
                    }
                }
            }
        }
    }
}
