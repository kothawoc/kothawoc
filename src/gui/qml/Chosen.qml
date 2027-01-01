import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// Files that go with what is being written.
Flow {
    id: chosen
    property var files: [] // with path, name and size
    readonly property var paths: files.map(f => f.path)
    visible: files.length > 0
    spacing: 4

    function add(list) {
        const all = files.concat((list || []).filter(f => !files.some(x => x.path === f.path)))
        if (all.length > 20)
            window.say(qsTr("Up to 20 files go with one post."))
        files = all.slice(0, 20)
    }
    function choose() { core.chooseFiles(list => chosen.add(list)) }
    function clear() { files = [] }

    Repeater {
        model: chosen.files
        Button {
            required property var modelData
            required property int index
            width: Math.min(implicitWidth, chosen.width)
            text: window.plain(modelData.name) + " (" + window.size(modelData.size) + ")  \u2715"
            Accessible.name: qsTr("Leave out %1").arg(modelData.name)
            onClicked: chosen.files = chosen.files.filter((f, i) => i !== index)
        }
    }
}
