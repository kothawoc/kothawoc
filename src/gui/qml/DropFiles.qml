import QtQuick

// Takes files that are dragged onto a page from another program.
DropArea {
    id: drop
    required property Item page // also its footer, which is not in what it holds
    property var to: null // a Chosen
    parent: page
    anchors.fill: parent
    z: 1
    enabled: core.desktop && visible
    onEntered: drag => drag.accepted = drag.hasUrls
    onDropped: event => {
        event.accept(Qt.CopyAction) // moving would delete them where they came from
        to.add(core.filesOf(event.urls))
    }
    Rectangle {
        anchors.fill: parent
        visible: drop.containsDrag
        color: "#332e9e6b"
        border.width: 3
        border.color: "#2e9e6b"
    }
}
