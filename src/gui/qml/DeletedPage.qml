import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// Files that can be brought back.
ScrollView {
    id: page
    readonly property string title: qsTr("Deleted files")
    property var items: []
    property int most: 100
    property bool loading: true
    contentWidth: availableWidth
    Component.onCompleted: core.call("deleted", {}, (r, error) => {
        loading = false
        if (error)
            window.say(error)
        items = r || []
    })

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
    }
}
