import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// Asks who wrote a post to connect.
ScrollView {
    id: page
    property var post: ({})
    readonly property string title: qsTr("Ask to connect")
    contentWidth: availableWidth
    ColumnLayout {
        width: page.availableWidth
        Card {
            Layout.margins: 12
            Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: qsTr("Ask %1 to connect?").arg(page.post.authorName || "") }
            Note { Layout.fillWidth: true; text: qsTr("They get your card and what you write here. It goes back the way the post came, from friend to friend. Those in between see for whom it is, but cannot read it. You are connected when they agree.") }
            TextArea { id: text; Layout.fillWidth: true; Layout.minimumHeight: 90; wrapMode: TextEdit.Wrap; placeholderText: qsTr("Who you are, and why you ask"); Accessible.name: placeholderText }
            Button { text: qsTr("Send"); highlighted: true; onClicked: window.ask("person.ask", { id: page.post.group, key: page.post.key, text: text.text }, () => { window.back(); window.say(qsTr("The request is on its way.")) }) }
        }
    }
}
