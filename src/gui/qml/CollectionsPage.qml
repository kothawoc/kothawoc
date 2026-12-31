import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// Calendars and address books.
ScrollView {
    id: page
    readonly property string title: qsTr("Calendars and address books")
    contentWidth: availableWidth
    readonly property var s: core.state
    property var sources: null // other contacts on this phone
    readonly property bool inPhone: !!(s.features || {}).phone
    property var calendars: []
    property var books: []
    readonly property var colors: ["#3f51b5", "#039be5", "#0b8043", "#7cb342", "#f6bf26", "#f4511e", "#d50000", "#8e24aa", "#616161"]

    function load() {
        if (!visible)
            return
        core.call("collections", { kind: "calendars" }, r => { if (r) calendars = r })
        core.call("collections", { kind: "contacts" }, r => { if (r) books = r })
    }
    onVisibleChanged: load()
    Component.onCompleted: load()
    Timer { id: soon; interval: 400; onTriggered: page.load() }
    Connections { target: core; function onChanged() { if (!soon.running) soon.start() } }

    // item is empty for a new one.
    function edit(kind, item) {
        editor.kind = kind
        editor.item = item
        editor.color = kind === "calendars" ? (item.color || colors[item.id ? 0 : calendars.length % colors.length]).substring(0, 7).toLowerCase() : ""
        name.text = item.name || ""
        editor.open()
        name.forceActiveFocus()
    }

    component Entry: RowLayout {
        id: entry
        required property var modelData
        property string kind
        Layout.fillWidth: true
        spacing: 10
        Rectangle {
            visible: entry.kind === "calendars"
            implicitWidth: 16
            implicitHeight: 16
            radius: 8
            color: (entry.modelData.color || page.colors[0]).substring(0, 7)
        }
        ColumnLayout {
            Layout.fillWidth: true
            spacing: 0
            Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: entry.modelData.name }
            Note { Layout.fillWidth: true; minor: true; visible: !!entry.modelData.level; text: ({ busy: qsTr("only when they are busy"), read: qsTr("only to read"), full: qsTr("shared, you can change it"), ended: qsTr("no longer shared with you, this is your copy") })[entry.modelData.level] || "" }
            Note { Layout.fillWidth: true; minor: true; text: entry.modelData.items === 0 ? qsTr("empty") : entry.kind === "contacts" ? qsTr("contacts: %1").arg(entry.modelData.items) : qsTr("entries: %1").arg(entry.modelData.items) }
        }
        Button { text: qsTr("Change"); Accessible.name: qsTr("Change %1").arg(entry.modelData.name); onClicked: page.edit(entry.kind, entry.modelData) }
    }

    ColumnLayout {
        width: page.availableWidth
        spacing: 12

        Card {
            visible: !core.desktop
            Layout.margins: 12
            Layout.bottomMargin: 0
            Note { font.bold: true; text: qsTr("On this phone") }
            Note { Layout.fillWidth: true; visible: !page.inPhone; text: qsTr("Your calendars and contacts can appear in the phone's own apps, where you can also add and change entries.") }
            CheckBox {
                id: show
                readonly property bool on: page.inPhone
                Layout.fillWidth: true
                text: qsTr("Show them in the phone's apps")
                checked: on
                onOnChanged: checked = on
                onToggled: {
                    window.ask("feature", { name: "phone", yes: checked })
                    if (checked)
                        core.askForPhone()
                }
            }
            Note { Layout.fillWidth: true; visible: text !== ""; textFormat: Text.PlainText; text: page.s.phone || "" }
            Button { visible: !!page.s.phone; text: qsTr("Allow"); onClicked: core.askForPhone() }
            CheckBox {
                readonly property bool on: page.s.answers === true
                Layout.fillWidth: true
                visible: page.inPhone
                text: qsTr("Send my answers to invitations by mail")
                checked: on
                onOnChanged: checked = on
                onToggled: window.ask("phone.answers", { yes: checked })
            }
            Note { Layout.fillWidth: true; minor: true; visible: page.inPhone; text: qsTr("When you answer one in the calendar app, whoever invited you gets a mail. This needs a mail account with the address that was invited.") }
            Button {
                visible: page.inPhone && !page.s.phone && page.sources === null
                text: qsTr("Copy contacts from other accounts")
                onClicked: window.ask("phone.sources", {}, r => page.sources = r)
            }
            Note { Layout.fillWidth: true; visible: page.sources !== null; text: page.sources && page.sources.length === 0 ? qsTr("There are no other contacts on this phone.") : qsTr("Each gets an address book of its own, on all your devices. Nothing changes in the other account, and later changes there are not copied. You can do this again to get new ones.") }
            Repeater {
                model: page.sources || []
                RowLayout {
                    id: source
                    required property var modelData
                    property bool busy: false
                    Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: (modelData.name || qsTr("Only on this phone")) + "  \u00b7  " + modelData.count }
                    Button {
                        text: source.busy ? qsTr("Copying\u2026") : qsTr("Copy")
                        enabled: !source.busy
                        onClicked: {
                            source.busy = true
                            core.call("phone.take", { kind: source.modelData.type, name: source.modelData.name }, (r, e) => {
                                source.busy = false
                                window.say(e ? e : r.count === 0 ? qsTr("There were no new ones.") : qsTr("Copied to the address book \"%1\": %2").arg(source.modelData.book).arg(r.count))
                                page.load()
                            })
                        }
                    }
                }
            }
            Note { Layout.fillWidth: true; minor: true; visible: page.inPhone; text: qsTr("If a calendar does not show up, look for \"PersonalSync\" in the calendar app's list of calendars or accounts. Not every app shows tasks and notes.") }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Layout.topMargin: core.desktop ? 12 : 0
            Note { font.bold: true; text: qsTr("Calendars") }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("For events, tasks and notes. They are the same on all your devices.") }
            Repeater { model: page.calendars; Entry { kind: "calendars" } }
            Button { text: qsTr("New calendar"); onClicked: page.edit("calendars", {}) }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("Address books") }
            Note { Layout.fillWidth: true; minor: true; visible: !core.desktop; text: qsTr("The phone shows the contacts of all of them in one list.") }
            Repeater { model: page.books; Entry { kind: "contacts" } }
            Button { text: qsTr("New address book"); onClicked: page.edit("contacts", {}) }
        }

        Note {
            visible: core.desktop
            Layout.fillWidth: true
            Layout.leftMargin: 24
            Layout.rightMargin: 24
            Layout.bottomMargin: 12
            minor: true
            text: qsTr("To see and change what is in them, use a program such as Thunderbird. Settings shows how to connect it.")
        }
    }

    Dialog {
        id: editor
        property string kind
        property var item: ({})
        property string color
        readonly property bool calendar: kind === "calendars"
        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(parent.width - 32, 420)
        modal: true
        title: item.id ? qsTr("Change") : calendar ? qsTr("New calendar") : qsTr("New address book")
        ColumnLayout {
            anchors.fill: parent
            spacing: 12
            TextField { id: name; Layout.fillWidth: true; maximumLength: 60; placeholderText: qsTr("Name"); Accessible.name: qsTr("Name"); onAccepted: if (save.enabled) editor.accept() }
            Flow {
                Layout.fillWidth: true
                visible: editor.calendar
                spacing: 6
                Repeater {
                    // One chosen in another program is offered too.
                    model: page.colors.includes(editor.color) || !editor.color ? page.colors : [editor.color].concat(page.colors)
                    AbstractButton {
                        id: swatch
                        required property string modelData
                        implicitWidth: 34
                        implicitHeight: 34
                        checked: editor.color === modelData
                        Accessible.name: qsTr("Colour %1").arg(modelData)
                        onClicked: editor.color = modelData
                        background: Rectangle {
                            radius: 17
                            color: "transparent"
                            border.width: swatch.checked || swatch.visualFocus ? 2 : 0
                            border.color: swatch.palette.windowText
                        }
                        contentItem: Item { Rectangle { anchors.centerIn: parent; width: 24; height: 24; radius: 12; color: swatch.modelData } }
                    }
                }
            }
            Button { visible: !!editor.item.id && editor.item.items !== undefined; text: qsTr("Delete\u2026"); onClicked: { editor.close(); remove.open() } }
        }
        footer: DialogButtonBox {
            Button { text: qsTr("Cancel"); DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
            Button { id: save; enabled: name.text.trim() !== ""; text: editor.item.id ? qsTr("Save") : qsTr("Create"); DialogButtonBox.buttonRole: DialogButtonBox.AcceptRole }
        }
        onAccepted: window.ask(item.id ? "collection.change" : "collection.add", { id: item.id || "", kind: kind, name: name.text, color: color }, page.load)
    }

    Dialog {
        id: remove
        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(parent.width - 32, 420)
        modal: true
        readonly property bool shared: !!editor.item.level && editor.item.level !== "ended"
        title: shared ? qsTr("Remove from your devices?") : qsTr("Delete on all devices?")
        ColumnLayout {
            anchors.fill: parent
            Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: remove.shared ? qsTr("\"%1\" stays with its owner. You can show it again on the owner's page.").arg(editor.item.name) : editor.item.items ? qsTr("\"%1\" and what is in it (%2) will be deleted on all your devices.").arg(editor.item.name).arg(editor.item.items) : qsTr("\"%1\" is empty. It will be deleted on all your devices.").arg(editor.item.name || "") }
        }
        footer: DialogButtonBox {
            Button { text: qsTr("Cancel"); DialogButtonBox.buttonRole: DialogButtonBox.RejectRole }
            Button { text: qsTr("Delete"); DialogButtonBox.buttonRole: DialogButtonBox.AcceptRole }
        }
        onAccepted: window.ask("collection.remove", { id: editor.item.id }, page.load)
    }
}
