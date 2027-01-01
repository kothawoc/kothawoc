import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// One post.
Card {
    id: card
    property var post: ({})
    property bool showGroup: false
    property bool opens: false // to its thread
    signal answer()
    readonly property real indent: Math.min(post.depth || 0, 6) * 14
    // The subject was made from the text, which would repeat it.
    readonly property bool untitled: !!post.rich && post.plain === post.subject
    Layout.leftMargin: 12 + indent
    Layout.rightMargin: 12

    RowLayout {
        Note {
            Layout.fillWidth: true
            minor: true
            textFormat: Text.PlainText
            text: (card.post.authorName || "") + (card.post.known ? "" : " " + qsTr("(not in your address book)")) + "  \u00b7  " + new Date(card.post.time).toLocaleString(Qt.locale(), Locale.ShortFormat) + (card.showGroup ? "  \u00b7  " + card.post.groupTitle : "")
        }
        ToolButton {
            text: "\u22ee"
            visible: !card.opens
            Accessible.name: qsTr("More about this post")
            onClicked: menu.popup()
            Menu {
                id: menu
                MenuItem { text: qsTr("Copy"); onTriggered: core.copy(card.post.text) }
                MenuItem { text: qsTr("How it came here"); onTriggered: window.say(card.post.way.length ? qsTr("Through: %1").arg(card.post.way.slice().reverse().join(" \u2192 ")) : qsTr("It was written on this device.")) }
                MenuItem { text: qsTr("Ask %1 to connect\u2026").arg(window.plain(card.post.authorName)); enabled: !card.post.mine && !(core.state.people || []).some(p => p.id === card.post.author && p.met); onTriggered: window.askWriter(card.post) }
                MenuItem { text: qsTr("Do not show posts by %1").arg(window.plain(card.post.authorName)); enabled: !card.post.mine; onTriggered: window.ask("person.ignore", { id: card.post.author, yes: true }) }
                MenuItem { text: qsTr("Delete for everyone"); enabled: card.post.mayDelete === true; onTriggered: window.ask("group.delete", { id: card.post.group, key: card.post.key }) }
            }
        }
    }
    Note { Layout.fillWidth: true; visible: !card.post.depth && text !== "" && !card.untitled; font.bold: !card.post.read || card.post.unread > 0; textFormat: Text.PlainText; text: card.post.subject || "" }
    Item {
        id: part
        readonly property bool cut: card.opens && body.implicitHeight > 150
        Layout.fillWidth: true
        visible: !!card.post.rich
        implicitHeight: cut ? 130 : body.implicitHeight
        clip: cut
        Note {
            id: body
            font.bold: card.untitled && (!card.post.read || card.post.unread > 0)
            width: parent.width
            textFormat: Text.RichText
            text: card.post.rich || ""
            linkColor: palette.link; onLinkActivated: link => window.follow(link)
        }
    }
    Note { visible: part.visible && part.cut; text: "\u2026"; Accessible.ignored: true }
    Note {
        Layout.fillWidth: true
        visible: text !== "" && !card.post.rich && (!!card.post.depth || card.post.text !== card.post.subject)
        textFormat: Text.PlainText
        maximumLineCount: card.opens ? 4 : 100000
        elide: card.opens ? Text.ElideRight : Text.ElideNone
        text: card.post.text || ""
    }
    FileList { Layout.fillWidth: true; files: card.post.files || []; small: card.opens; tall: card.opens ? 180 : 420 }
    RowLayout {
        Button {
            visible: card.opens && card.post.here !== false
            flat: true
            text: !card.post.answers ? qsTr("Open") : card.post.unread > 0 ? qsTr("%1 answers, %2 unread").arg(card.post.answers).arg(card.post.unread) : qsTr("%1 answers").arg(card.post.answers)
            Accessible.name: qsTr("Open: %1").arg(card.post.subject)
            onClicked: window.thread(card.post)
        }
        Button { visible: !card.opens; flat: true; text: qsTr("Answer"); onClicked: card.answer() }
    }
}
