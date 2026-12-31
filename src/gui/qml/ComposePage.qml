import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// A new post.
ScrollView {
    id: page
    readonly property string title: qsTr("New post")
    property string group
    readonly property var groups: (core.state.groups || []).filter(g => g.mayPost && !g.onlyAnswer)
    contentWidth: availableWidth
    readonly property var chosen: groups[where.currentIndex] || ({})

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
                model: page.groups.map(g => g.title)
                Component.onCompleted: currentIndex = Math.max(0, page.groups.findIndex(g => g.id === page.group))
            }
            Note { Layout.fillWidth: true; minor: true; text: page.chosen.kind === "private" ? qsTr("Only the members of this group get it.") : qsTr("This group is public: friends of friends can read it, and see which devices it came through.") }
            TextField { id: subject; Layout.fillWidth: true; maximumLength: 150; placeholderText: qsTr("Subject"); Accessible.name: placeholderText }
            TextArea { id: text; Layout.fillWidth: true; Layout.minimumHeight: 180; wrapMode: TextEdit.Wrap; placeholderText: qsTr("Text"); Accessible.name: placeholderText }
            Note { Layout.fillWidth: true; minor: true; textFormat: Text.PlainText; text: qsTr("**bold**, *italic*, `code`, # heading, - list, > quote, [name](address)") }
            Button { text: qsTr("Post"); highlighted: true; enabled: !!page.chosen.id && text.text.trim() !== ""; onClicked: window.ask("group.post", { id: page.chosen.id, name: subject.text, text: text.text }, window.back) }
        }
    }
}
