import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// A framed group of things below each other.
Frame {
    default property alias content: column.data
    Layout.fillWidth: true
    ColumnLayout {
        id: column
        anchors.left: parent.left
        anchors.right: parent.right
        spacing: 8
    }
}
