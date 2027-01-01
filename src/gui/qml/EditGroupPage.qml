import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// Makes a group, or changes one.
ScrollView {
    id: page
    property var group: null
    readonly property string title: group ? qsTr("Settings of the group") : qsTr("New group")
    readonly property bool secret: group ? group.kind === "private" : closed.checked
    readonly property bool choose: secret || (posting.currentIndex > 0 && group !== null && posting.currentIndex < 3)
    property var people: group ? (group.kind === "private" ? group.members : group.posters) : []
    // Members who are not in the address book stay, too.
    readonly property var all: {
        const l = (core.state.people || []).map(p => ({ id: p.id, name: p.name }))
        const strangers = people.filter(id => id !== (core.state.me || {}).id && !l.some(p => p.id === id))
        return l.concat(strangers.map(id => ({ id: id, name: qsTr("Somebody unknown: %1").arg(id.substring(0, 8)) })))
    }
    readonly property var days: [30, 365, 3650, -1]
    readonly property var sizes: [250000, 5000000, 32 << 20]
    readonly property var rules: ["everyone", "replies", "named", "owner"]
    contentWidth: availableWidth

    function save() {
        const r = { name: name.text, text: description.text, days: days[keep.currentIndex], posting: rules[posting.currentIndex], list: page.people, larger: sizes[largest.currentIndex] }
        if (group)
            window.ask("group.change", Object.assign(r, { id: group.id }), window.back)
        else
            window.ask("group.create", Object.assign(r, { kind: secret ? "private" : "public", list: secret ? page.people : [] }), window.back)
    }

    ColumnLayout {
        width: page.availableWidth
        spacing: 12
        Card {
            Layout.margins: 12
            TextField { id: name; Layout.fillWidth: true; maximumLength: 100; placeholderText: qsTr("Name"); Accessible.name: placeholderText; text: page.group ? page.group.title : "" }
            TextArea { id: description; Layout.fillWidth: true; wrapMode: TextEdit.Wrap; placeholderText: qsTr("What it is about"); Accessible.name: placeholderText; text: page.group ? page.group.description : "" }
            ColumnLayout {
                visible: page.group === null
                RadioButton { id: closed; Layout.fillWidth: true; checked: true; text: qsTr("Private, for people that I choose") }
                RadioButton { Layout.fillWidth: true; text: qsTr("Public, for friends and friends of friends"); Component.onCompleted: if (contentItem.wrapMode !== undefined) contentItem.wrapMode = Text.Wrap }
                Note { Layout.fillWidth: true; minor: true; text: qsTr("This cannot be changed later.") }
            }
            Note { text: qsTr("Who can post") }
            ComboBox { id: posting; Layout.fillWidth: true; Accessible.name: qsTr("Who can post"); model: [qsTr("Everyone"), qsTr("Everyone can answer, chosen people can begin"), qsTr("Only chosen people"), qsTr("Only me")]; currentIndex: page.group ? page.rules.indexOf(page.group.posting) : 0 }
            Note { Layout.fillWidth: true; minor: true; visible: page.secret && (posting.currentIndex === 1 || posting.currentIndex === 2); text: qsTr("In a private group, that is only you for now.") }
            Note { text: qsTr("Posts are kept") }
            ComboBox { id: keep; Layout.fillWidth: true; Accessible.name: qsTr("Posts are kept"); model: [qsTr("A month"), qsTr("A year"), qsTr("Ten years"), qsTr("For good")]; currentIndex: page.group ? Math.max(0, page.days.indexOf(page.group.days)) : 1 }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Others can keep them for longer.") }
            Note { text: qsTr("Largest post") }
            ComboBox { id: largest; Layout.fillWidth: true; Accessible.name: qsTr("Largest post"); model: [qsTr("250 kB, for text"), qsTr("5 MB, for pictures"), qsTr("32 MB, for videos")]; currentIndex: page.group ? page.sizes.findIndex((s, i) => page.group.most <= s || i === 2) : 2 }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Files that are larger go in several posts.") }
        }
        Card {
            visible: page.choose
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: page.secret ? qsTr("Members, besides you") : qsTr("Chosen people") }
            Note { Layout.fillWidth: true; minor: true; visible: page.all.length === 0; text: qsTr("There is nobody in your address book who has this app.") }
            Repeater {
                model: page.all
                Tick {
                    required property var modelData
                    Layout.fillWidth: true
                    text: window.plain(modelData.name)
                    checked: page.people.indexOf(modelData.id) >= 0
                    onToggled: {
                        const l = page.people.filter(p => p !== modelData.id)
                        page.people = checked ? l.concat([modelData.id]) : l
                        checked = Qt.binding(() => page.people.indexOf(modelData.id) >= 0)
                    }
                }
            }
            Button { visible: page.all.length > 1; text: qsTr("Add all my friends"); onClicked: page.people = page.people.concat((core.state.people || []).filter(p => p.trusted && page.people.indexOf(p.id) < 0).map(p => p.id)) }
            Note { Layout.fillWidth: true; minor: true; visible: page.secret; text: qsTr("New members also get the posts from before. Whoever is taken out gets nothing new, but keeps what they have.") }
        }
        RowLayout {
            Layout.margins: 12
            Button { Layout.fillWidth: true; highlighted: true; enabled: name.text.trim() !== ""; text: page.group ? qsTr("Save") : qsTr("Make the group"); onClicked: page.save() }
            Button { visible: page.group !== null; text: qsTr("Delete the group"); onClicked: really.open() }
        }
        Dialog {
            id: really
            parent: Overlay.overlay
            anchors.centerIn: parent
            width: Math.min(parent.width - 32, 400)
            modal: true
            title: qsTr("Delete it for everyone?")
            contentItem: Note { text: qsTr("All posts are deleted, on every device that hears of it. It cannot be brought back.") }
            standardButtons: Dialog.Cancel | Dialog.Yes
            onAccepted: window.ask("group.remove", { id: page.group.id }, () => { window.back(); window.back() })
        }
    }
}
