import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// A post with all answers.
Page {
    id: page
    property string group
    property string key
    property var posts: []
    property var answering: null
    readonly property var about: (core.state.groups || []).find(g => g.id === group) || ({})
    title: about.title || ""

    function load() {
        core.call("group.thread", { id: group, key: key }, (r, error) => {
            if (error) {
                if (window.leave(page))
                    window.say(error)
                return
            }
            if (JSON.stringify(r) !== JSON.stringify(posts)) {
                posts = r
                rows.follow(r.map(p => p.key))
            }
            const unread = r.filter(p => !p.read).map(p => p.key)
            if (unread.length && visible && window.active)
                core.call("group.read", { id: group, list: unread })
        })
    }
    property bool sending: false
    function send() {
        if (sending || posts.length === 0 || text.finished().trim() === "" && added.files.length === 0)
            return
        sending = true // large files take a moment
        core.call("group.post", { id: group, text: text.text, key: (answering || posts[0]).key, files: added.paths }, (r, error) => {
            sending = false
            if (error) {
                window.say(error)
                return
            }
            text.clear()
            added.clear()
            answering = null
        })
    }
    // Again when it is looked at, to note as read what came meanwhile.
    readonly property bool seen: visible && window.active
    onSeenChanged: if (seen) load()
    Component.onCompleted: load()
    Timer { id: soon; interval: 200; onTriggered: page.load() }
    Connections { target: core; function onChanged() { if (!soon.running) soon.start() } }

    DropFiles { page: page; to: added; enabled: core.desktop && page.about.mayPost === true }
    ScrollView {
        id: scroll
        anchors.fill: parent
        contentWidth: availableWidth
        ColumnLayout {
            width: scroll.availableWidth
            spacing: 8
            Item { Layout.preferredHeight: 4 }
            Repeater {
                model: Rows { id: rows }
                PostCard { required property int index; post: page.posts[index] || ({}); onAnswer: { page.answering = post; text.area.forceActiveFocus() } }
            }
            Item { Layout.preferredHeight: 4 }
        }
    }
    footer: ToolBar {
        visible: page.about.mayPost === true
        ColumnLayout {
            anchors.left: parent.left
            anchors.right: parent.right
            RowLayout {
                visible: page.answering !== null
                Layout.leftMargin: 8
                Note { Layout.fillWidth: true; minor: true; wrapMode: Text.NoWrap; elide: Text.ElideRight; textFormat: Text.PlainText; text: page.answering ? qsTr("To %1: %2").arg(page.answering.authorName).arg(page.answering.text.split("\n")[0]) : "" }
                ToolButton { text: "\u00d7"; Accessible.name: qsTr("Reply to the first post instead"); onClicked: page.answering = null }
            }
            Chosen { id: added; Layout.fillWidth: true; Layout.margins: 6 }
            RowLayout {
                Layout.margins: 6
                ToolButton { Layout.alignment: Qt.AlignBottom; text: "+"; Accessible.name: qsTr("Add pictures or files"); ToolTip.visible: hovered; ToolTip.text: Accessible.name; onClicked: added.choose() }
                Editor { id: text; Layout.fillWidth: true; small: true; most: 140; placeholder: qsTr("Reply") }
                Button { Layout.alignment: Qt.AlignBottom; text: qsTr("Post"); highlighted: true; enabled: !page.sending && (!text.empty || added.files.length > 0); onClicked: page.send() }
            }
        }
    }
}
