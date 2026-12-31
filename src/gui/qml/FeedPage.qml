import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// The newest posts of the groups that the user subscribes to.
ScrollView {
    id: page
    contentWidth: availableWidth
    readonly property var groups: core.state.groups || []
    property var threads: []
    readonly property bool named: (core.state.me || {}).confirmed === true

    function load() {
        if (visible)
            core.call("feed", {}, r => { if (r && JSON.stringify(r) !== JSON.stringify(threads)) threads = r })
    }
    onVisibleChanged: load()
    Component.onCompleted: load()
    Timer { id: soon; interval: 300; onTriggered: page.load() }
    Connections { target: core; function onChanged() { if (!soon.running) soon.start() } }

    ColumnLayout {
        width: page.availableWidth
        spacing: 12

        RowLayout {
            Layout.margins: 12
            Layout.bottomMargin: 0
            Button { Layout.fillWidth: true; text: qsTr("New post"); highlighted: true; enabled: page.groups.some(g => g.mayPost && !g.onlyAnswer); onClicked: window.compose("") }
            Button { Layout.fillWidth: true; text: qsTr("Groups"); onClicked: window.groups() }
        }
        Note {
            Layout.fillWidth: true
            Layout.margins: 24
            horizontalAlignment: Text.AlignHCenter
            visible: page.threads.length === 0
            text: !page.named ? qsTr("Groups are for talking with friends, and friends of friends. Make your card first, under People.") : page.groups.some(g => g.subscribed) ? qsTr("Nothing has been posted yet.") : qsTr("You have not subscribed to any group. Under Groups you see those of your friends, and can make your own.")
        }
        Repeater {
            model: page.threads
            PostCard { required property var modelData; post: modelData; showGroup: true; opens: true }
        }
        Item { Layout.preferredHeight: 1 }
    }
}
