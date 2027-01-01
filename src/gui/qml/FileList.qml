import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// The pictures, videos and other files of a post.
ColumnLayout {
    id: list
    property var files: []
    property int tall: 360
    // The same files in a new list would stop a video.
    property var shown: []
    onFilesChanged: if (JSON.stringify(files) !== JSON.stringify(shown)) shown = files
    property bool small: false // only a look, where the post can be opened
    visible: files.length > 0
    spacing: 6

    Repeater {
        model: list.shown
        ColumnLayout {
            id: row
            required property var modelData
            readonly property bool whole: modelData.have >= modelData.parts
            readonly property bool pictured: image.status === Image.Ready
            property bool failed: false
            property string film // while it plays
            Layout.fillWidth: true
            spacing: 2
            Component.onCompleted: fetch()
            function fetch() {
                const ref = modelData.ref
                if (!whole || !ref || modelData.look !== "picture")
                    return
                if (window.pictures[ref])
                    image.source = window.pictures[ref]
                else
                    core.call("file.look", { key: ref }, (r, error) => {
                        if (error) {
                            if (row)
                                row.failed = true
                            return
                        }
                        window.remember(ref, r.picture)
                        if (row)
                            image.source = r.picture
                    })
            }

            Image {
                id: image
                visible: row.pictured
                asynchronous: true
                fillMode: Image.PreserveAspectFit
                horizontalAlignment: Image.AlignLeft
                // As wide as there is room, without asking how wide the list is: that in turn
                // depends on this, and both would stay at whatever came first.
                readonly property size pictureSize: sourceSize
                readonly property real most: pictureSize.height > 0 ? pictureSize.width * Math.min(1, list.tall / pictureSize.height) : 0
                Layout.fillWidth: true
                Layout.preferredWidth: most
                Layout.maximumWidth: most
                Layout.preferredHeight: pictureSize.width > 0 ? width * pictureSize.height / pictureSize.width : 0
                Accessible.role: Accessible.Graphic
                Accessible.name: row.modelData.name
                TapHandler { onTapped: window.picture(row.modelData, image.source) }
            }
            Loader {
                id: player
                active: row.film !== ""
                visible: active
                Layout.fillWidth: true
                Layout.preferredHeight: active && status === Loader.Ready ? item.wanted : 0
                onLoaded: { item.file = row.film; item.most = Qt.binding(() => list.tall) }
                onStatusChanged: if (status === Loader.Error) { row.film = ""; window.say(qsTr("Videos cannot be played here, as Qt Multimedia is missing. Save it and open it with another program.")) }
                Component.onCompleted: setSource("VideoView.qml")
            }
            RowLayout {
                visible: !(list.small && row.pictured)
                Layout.fillWidth: true
                Button {
                    visible: !!row.modelData.ref && row.whole && (row.modelData.look === "video" || row.modelData.look === "sound")
                    text: row.film ? qsTr("Stop") : qsTr("Play")
                    Accessible.name: row.film ? qsTr("Stop") : qsTr("Play %1").arg(row.modelData.name)
                    onClicked: {
                        if (row.film)
                            row.film = ""
                        else
                            window.ask("file.play", { key: row.modelData.ref }, r => { if (row) row.film = core.fileUrl(r.path) })
                    }
                }
                Note {
                    Layout.fillWidth: true
                    minor: true
                    wrapMode: Text.NoWrap
                    elide: Text.ElideMiddle
                    textFormat: Text.PlainText
                    text: row.modelData.name + "  \u00b7  " + window.size(row.modelData.size)
                }
                ToolButton {
                    visible: !!row.modelData.ref && row.whole
                    text: "\u2193"
                    Accessible.name: qsTr("Save %1").arg(row.modelData.name)
                    ToolTip.visible: hovered
                    ToolTip.text: qsTr("Save with the downloads")
                    onClicked: window.keepFile(row.modelData.ref)
                }
            }
            Note { Layout.fillWidth: true; minor: true; visible: !row.whole; text: row.modelData.ref ? qsTr("%1 of %2 parts are here so far.").arg(row.modelData.have).arg(row.modelData.parts) : qsTr("Subscribe to the group to get this file.") }
            Note { Layout.fillWidth: true; minor: true; visible: row.failed; text: qsTr("This picture cannot be shown here.") }
        }
    }
}
