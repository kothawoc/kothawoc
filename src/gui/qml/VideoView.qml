import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import QtMultimedia

// Plays a video or sound in its place.
ColumnLayout {
    id: view
    property url file
    property int most: 360
    readonly property size size: player.hasVideo && out.sourceRect.width > 0 ? Qt.size(out.sourceRect.width, out.sourceRect.height) : Qt.size(0, 0)
    readonly property real wanted: (size.width > 0 ? Math.min(most, width * size.height / size.width) : 0) + bar.implicitHeight + 4
    function time(ms) { const s = Math.floor(ms / 1000); return Math.floor(s / 60) + ":" + String(s % 60).padStart(2, "0") }
    spacing: 4

    MediaPlayer {
        id: player
        source: view.file
        videoOutput: out
        audioOutput: AudioOutput {}
        onSourceChanged: if (source != "") play()
        onErrorOccurred: (error, text) => problem.text = qsTr("This cannot be played: %1").arg(text)
    }
    VideoOutput {
        id: out
        Layout.fillWidth: true
        Layout.fillHeight: true
        visible: view.size.width > 0
        TapHandler { onTapped: player.playing ? player.pause() : player.play() }
    }
    RowLayout {
        id: bar
        Layout.fillWidth: true
        ToolButton { text: player.playing ? qsTr("Pause") : qsTr("Play"); onClicked: player.playing ? player.pause() : player.play() }
        Slider { Layout.fillWidth: true; to: Math.max(1, player.duration); value: player.position; enabled: player.seekable; Accessible.name: qsTr("Position"); onMoved: player.position = value }
        Note { minor: true; text: view.time(player.position) + " / " + view.time(player.duration) }
    }
    Note { id: problem; Layout.fillWidth: true; visible: text !== ""; minor: true; textFormat: Text.PlainText }
}
