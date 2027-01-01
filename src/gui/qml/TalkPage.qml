import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// A conversation with one person.
Page {
    id: page
    property string personId
    readonly property var person: (core.state.people || []).find(p => p.id === personId) || ({ name: "" })
    title: person.name
    property var messages: []
    property var answering: null
    readonly property bool seen: visible && window.active && list.atYEnd

    function load() {
        core.call("talk", { id: personId }, r => {
            if (!r || JSON.stringify(r) === JSON.stringify(messages))
                return
            const end = list.atYEnd || messages.length === 0
            messages = r
            rows.follow(r.map(m => m.key))
            if (end)
                Qt.callLater(list.positionViewAtEnd)
            look()
        })
    }
    function look() {
        if (seen && person.unread > 0)
            core.call("talk.read", { id: personId })
    }
    property bool sending: false
    function send() {
        if (sending || text.finished().trim() === "" && added.files.length === 0)
            return
        sending = true // large files take a moment
        core.call("talk.say", { id: personId, text: text.text, key: answering ? answering.key : "", files: added.paths }, (r, error) => {
            sending = false
            if (error) {
                window.say(error)
                return
            }
            text.clear()
            added.clear()
            answering = null
            list.positionViewAtEnd()
        })
    }
    function quote(m) { return (m.mine ? qsTr("You") : page.title) + ": " + (m.text || m.files.map(f => f.name).join(", ")).split("\n")[0].substring(0, 80) }

    Component.onCompleted: load()
    onSeenChanged: look()
    onPersonChanged: look()
    Connections { target: core; function onChanged() { page.load() } }

    ListView {
        id: list
        anchors.fill: parent
        clip: true
        spacing: 6
        // No margins: with one at the bottom, positionViewAtEnd stops short of atYEnd.
        header: Item { implicitHeight: 12 }
        footer: Item { implicitHeight: 12 }
        model: Rows { id: rows }
        ScrollBar.vertical: ScrollBar {}
        // When the keyboard opens, the end stays in sight.
        property real was: 0
        onHeightChanged: {
            if (contentY + was >= originY + contentHeight - 4)
                Qt.callLater(positionViewAtEnd)
            was = height
        }
        delegate: Item {
            id: item
            required property int index
            readonly property var modelData: page.messages[index] || ({})
            readonly property var before: index > 0 ? page.messages[index - 1] : null
            readonly property date when: new Date(modelData.time)
            readonly property bool newDay: !before || new Date(before.time).toDateString() !== when.toDateString()
            readonly property var answered: modelData.answers ? page.messages.find(m => m.key === modelData.answers) : null
            width: ListView.view.width
            implicitHeight: column.implicitHeight
            ColumnLayout {
                id: column
                width: parent.width
                spacing: 6
                Note { visible: item.newDay; Layout.alignment: Qt.AlignHCenter; minor: true; text: item.when.toLocaleDateString(Qt.locale(), Locale.LongFormat) }
                Rectangle {
                    Layout.alignment: item.modelData.mine ? Qt.AlignRight : Qt.AlignLeft
                    Layout.leftMargin: 12
                    Layout.rightMargin: 12
                    Layout.preferredWidth: inner.width + 20
                    implicitHeight: inner.height + 14
                    radius: 8
                    color: item.modelData.mine ? Qt.alpha(palette.highlight, 0.22) : palette.base
                    border.color: Qt.alpha(palette.text, 0.15)
                    Column {
                        id: inner
                        x: 10
                        y: 7
                        spacing: 3
                        readonly property real most: list.width * 0.8 - 44
                        width: Math.min(most, Math.max(body.visible ? body.implicitWidth : 0, foot.implicitWidth, card.visible ? Math.max(card.implicitWidth, 160) : 0, quoted.visible ? quoted.implicitWidth : 0, files.visible ? most : 0))
                        Note { id: quoted; visible: !!item.answered; width: parent.width; minor: true; wrapMode: Text.NoWrap; elide: Text.ElideRight; font.italic: true; textFormat: Text.PlainText; text: item.answered ? page.quote(item.answered) : "" }
                        ColumnLayout {
                            id: card
                            readonly property var contact: item.modelData.contact || null
                            visible: contact !== null
                            width: parent.width
                            spacing: 2
                            Note { minor: true; text: qsTr("Contact") }
                            Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: card.contact ? card.contact.name : "" }
                            Note { Layout.fillWidth: true; visible: text !== ""; textFormat: Text.PlainText; text: card.contact ? card.contact.lines.join("\n") : "" }
                            Button {
                                visible: !item.modelData.mine
                                enabled: card.contact !== null && !card.contact.kept
                                text: enabled ? qsTr("Add to my address book") : qsTr("In the address book")
                                onClicked: window.ask("talk.keep", { id: page.personId, key: item.modelData.key })
                            }
                        }
                        FileList { id: files; width: parent.width; files: item.modelData.files || []; tall: 300 }
                        Note { id: body; visible: !card.visible && text !== ""; width: parent.width; textFormat: item.modelData.rich ? Text.RichText : Text.PlainText; wrapMode: Text.Wrap; text: item.modelData.rich || item.modelData.text || ""; linkColor: palette.link; onLinkActivated: link => window.follow(link) }
                        Note {
                            id: foot
                            minor: true
                            anchors.right: parent.right
                            text: item.when.toLocaleTimeString(Qt.locale(), Locale.ShortFormat) + (item.modelData.mine ? "  \u00b7  " + (item.modelData.arrived ? qsTr("arrived") : qsTr("waiting")) : "")
                        }
                    }
                    TapHandler { acceptedButtons: Qt.RightButton; onTapped: menu.popup() }
                    TapHandler { onLongPressed: menu.popup() }
                    Menu {
                        id: menu
                        MenuItem { text: qsTr("Reply"); onTriggered: { page.answering = item.modelData; text.area.forceActiveFocus() } }
                        MenuItem { text: qsTr("Copy"); onTriggered: core.copy(item.modelData.text) }
                        MenuItem { text: qsTr("Delete on both sides"); enabled: item.modelData.mine; onTriggered: window.ask("talk.delete", { id: page.personId, key: item.modelData.key }) }
                    }
                }
            }
        }
        Note {
            anchors.centerIn: parent
            width: parent.width - 64
            horizontalAlignment: Text.AlignHCenter
            visible: page.messages.length === 0
            minor: true
            text: qsTr("Only the devices of you two have what is written here. If none of theirs is online, it waits.")
        }
    }

    // Whom to send. Nothing goes before the user has seen what is in it.
    Dialog {
        id: chooser
        property var found: []
        property var chosen: null
        function look() { core.call("contacts", { text: search.text }, r => found = r || []) }
        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(parent.width - 32, 420)
        height: Math.min(parent.height - 64, 520)
        modal: true
        title: chosen ? qsTr("Send this contact to %1?").arg(window.plain(page.title)) : qsTr("Send a contact")
        onAboutToShow: { chosen = null; search.clear(); look() }
        ColumnLayout {
            anchors.fill: parent
            TextField { id: search; visible: !chooser.chosen; Layout.fillWidth: true; placeholderText: qsTr("Name"); Accessible.name: placeholderText; onTextEdited: chooser.look() }
            ListView {
                visible: !chooser.chosen
                Layout.fillWidth: true
                Layout.fillHeight: true
                clip: true
                model: chooser.found
                ScrollBar.vertical: ScrollBar {}
                delegate: ItemDelegate {
                    required property var modelData
                    width: ListView.view.width
                    contentItem: Note { textFormat: Text.PlainText; wrapMode: Text.NoWrap; elide: Text.ElideRight; text: modelData.name }
                    onClicked: chooser.chosen = modelData
                }
                Note { anchors.centerIn: parent; minor: true; visible: chooser.found.length === 0; text: qsTr("There is nobody with that name in your address books.") }
            }
            ScrollView {
                id: preview
                visible: !!chooser.chosen
                Layout.fillWidth: true
                Layout.fillHeight: true
                contentWidth: availableWidth
                ColumnLayout {
                    width: preview.availableWidth
                    Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: chooser.chosen ? chooser.chosen.name : "" }
                    Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: chooser.chosen ? chooser.chosen.lines.join("\n") : "" }
                    Note { Layout.fillWidth: true; minor: true; text: qsTr("Your own notes about them are not sent.") }
                }
            }
        }
        footer: DialogButtonBox {
            Button { text: qsTr("Cancel"); DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
            Button {
                visible: !!chooser.chosen
                text: qsTr("Send")
                DialogButtonBox.buttonRole: DialogButtonBox.ActionRole
                onClicked: window.ask("talk.contact", { id: page.personId, key: chooser.chosen.id }, () => { chooser.close(); list.positionViewAtEnd() })
            }
        }
    }

    DropFiles { page: page; to: added; enabled: core.desktop && page.person.trusted === true }
    footer: ToolBar {
        ColumnLayout {
            anchors.left: parent.left
            anchors.right: parent.right
            RowLayout {
                visible: page.answering !== null
                Layout.leftMargin: 8
                Note { Layout.fillWidth: true; minor: true; wrapMode: Text.NoWrap; elide: Text.ElideRight; textFormat: Text.PlainText; text: page.answering ? page.quote(page.answering) : "" }
                ToolButton { text: "\u00d7"; Accessible.name: qsTr("Do not reply to this one"); onClicked: page.answering = null }
            }
            Chosen { id: added; Layout.fillWidth: true; Layout.margins: 6 }
            RowLayout {
                Layout.margins: 6
                ToolButton { Layout.alignment: Qt.AlignBottom; text: "+"; enabled: page.person.trusted === true; Accessible.name: qsTr("Send a file or a contact"); ToolTip.visible: hovered; ToolTip.text: Accessible.name; onClicked: more.popup()
                    Menu {
                        id: more
                        MenuItem { text: qsTr("Pictures or files\u2026"); onTriggered: added.choose() }
                        MenuItem { text: qsTr("A contact\u2026"); onTriggered: chooser.open() }
                    }
                }
                Editor {
                    id: text
                    Layout.fillWidth: true
                    small: true
                    enterSends: true
                    most: 120
                    area.enabled: page.person.trusted === true
                    placeholder: area.enabled ? qsTr("Message") : qsTr("Not connected directly")
                    onSubmit: page.send()
                }
                Button { Layout.alignment: Qt.AlignBottom; text: qsTr("Send"); highlighted: true; enabled: !page.sending && (!text.empty || added.files.length > 0); onClicked: page.send() }
            }
        }
    }
}
