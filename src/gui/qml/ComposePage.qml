import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// A new post.
ScrollView {
    id: page
    readonly property string title: qsTr("New post")
    property string group
    readonly property var groups: (core.state.groups || []).filter(g => g.mayPost && !g.onlyAnswer)
    property bool posted: false
    contentWidth: availableWidth
    // What was not posted yet is there again the next time.
    Component.onCompleted: { subject.text = window.draft.subject || ""; text.text = window.draft.text || ""; added.files = window.draft.files || [] }
    Component.onDestruction: window.draft = posted ? {} : { subject: subject.text, text: text.finished(), files: added.files }
    readonly property var chosen: groups[where.currentIndex] || ({})
    property bool sending: false
    function send() {
        sending = true // large files take a moment
        core.call("group.post", { id: page.chosen.id, name: subject.text, text: text.finished(), files: added.paths }, (r, error) => {
            page.sending = false
            if (error) {
                window.say(error)
                return
            }
            page.posted = true
            window.leave(page)
        })
    }

    DropFiles { page: page; to: added }
    ColumnLayout {
        width: page.availableWidth
        spacing: 12
        Card {
            Layout.margins: 12
            Note { text: qsTr("Group") }
            ComboBox {
                id: where
                Layout.fillWidth: true
                Accessible.name: qsTr("Group")
                model: page.groups.map(g => window.plain(g.title))
                Component.onCompleted: currentIndex = Math.max(0, page.groups.findIndex(g => g.id === page.group))
            }
            Note { Layout.fillWidth: true; minor: true; text: page.chosen.kind === "private" ? qsTr("Only the members of this group get it.") : qsTr("This group is public: friends of friends can read it, and see which devices it came through.") }
            TextField { id: subject; Layout.fillWidth: true; maximumLength: 150; placeholderText: qsTr("Subject"); Accessible.name: placeholderText }
            Editor { id: text; Layout.fillWidth: true; least: 180; placeholder: qsTr("Text") }
            Chosen { id: added; Layout.fillWidth: true }
            Note { Layout.fillWidth: true; minor: true; visible: added.files.length > 0; text: qsTr("Photos are made smaller, and lose what the camera wrote about the place.") }
            Button { text: qsTr("Add pictures or files"); onClicked: added.choose() }
            Button { text: qsTr("Post"); highlighted: true; enabled: !page.sending && !!page.chosen.id && (!text.empty || added.files.length > 0); onClicked: page.send() }
        }
    }
}
