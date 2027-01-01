import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// One group: what is in it, and what the user does with it.
ScrollView {
    id: page
    property var group: ({}) // as it was when the page was opened
    readonly property var now: (core.state.groups || []).find(g => g.id === group.id) || Object.assign({}, group, { subscribed: false, here: false, mayPost: false })
    readonly property string title: now.title || ""
    property var threads: []
    property string problem: ""
    contentWidth: availableWidth

    function load() {
        core.call("group.posts", { id: group.id }, (r, error) => {
            problem = error || ""
            if (r && JSON.stringify(r) !== JSON.stringify(threads))
                threads = r
        })
    }
    property var collections: []
    Component.onCompleted: {
        load()
        if (now.kind === "private")
            core.call("collections", { kind: "calendars" }, a => core.call("collections", { kind: "contacts" }, b => {
                collections = [{ id: "calendars", name: qsTr("All my calendars together") }].concat(a || [], b || []).filter(c => !c.level || c.level === "ended")
            }))
    }
    Timer { id: soon; interval: 300; onTriggered: page.load() }
    // What is on another device is fetched once, and not at each change.
    Connections { target: core; function onChanged() { if (page.now.here && !soon.running) soon.start() } }

    ColumnLayout {
        width: page.availableWidth
        spacing: 12
        Card {
            Layout.margins: 12
            Layout.bottomMargin: 0
            Note { Layout.fillWidth: true; visible: text !== ""; textFormat: Text.PlainText; text: page.now.description || "" }
            Note { Layout.fillWidth: true; minor: true; textFormat: Text.PlainText; text: page.now.mine ? qsTr("Your group") : qsTr("A group by %1").arg(page.now.ownerName || "") }
            Note { Layout.fillWidth: true; minor: true; text: page.now.kind === "private" ? qsTr("Private: only its %1 members have it and know of it.").arg(page.now.members.length + (page.now.members.indexOf(page.now.owner) < 0 ? 1 : 0)) : qsTr("Public: it goes from friend to friend. Whoever has it can see which devices a post came through, so also who is connected with whom.") }
            Note { Layout.fillWidth: true; minor: true; visible: !!page.now.days; text: page.now.days < 0 ? qsTr("Posts are kept for good.") : qsTr("Posts are kept for %1 days.").arg(page.now.days || 0) }
            Note { Layout.fillWidth: true; font.bold: true; visible: page.now.removed === true; text: qsTr("Its owner has removed this group.") }
            Note { Layout.fillWidth: true; visible: page.now.alone === true; text: qsTr("You are not connected to any other member, so nothing gets through. Connect with one under People.") }
            Tick { Layout.fillWidth: true; text: qsTr("Subscribe"); checked: page.now.subscribed === true; onToggled: { window.ask("group.subscribe", { id: page.group.id, yes: checked }, page.load); checked = Qt.binding(() => page.now.subscribed === true) } }
            Tick { Layout.fillWidth: true; text: qsTr("Notify me of each post"); visible: page.now.subscribed === true; checked: page.now.notify === true; onToggled: { window.ask("group.notify", { id: page.group.id, yes: checked }); checked = Qt.binding(() => page.now.notify === true) } }
        }
        RowLayout {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Button { Layout.fillWidth: true; text: qsTr("New post"); highlighted: true; visible: page.now.mayPost === true && !page.now.onlyAnswer; onClicked: window.compose(page.group.id) }
            Button { Layout.fillWidth: true; text: qsTr("All read"); visible: page.now.unread > 0; onClicked: window.ask("group.read", { id: page.group.id }) }
            Button { Layout.fillWidth: true; text: qsTr("Settings"); visible: page.now.mine === true && page.now.here === true && !page.now.removed; onClicked: window.editGroup(page.now) }
        }
        Note { Layout.fillWidth: true; Layout.margins: 16; minor: true; visible: page.threads.length === 0; textFormat: Text.PlainText; text: page.problem || qsTr("There are no posts.") }
        Repeater {
            model: page.threads
            PostCard { required property var modelData; post: Object.assign({ here: page.now.here }, modelData); opens: true }
        }
        Card {
            visible: page.now.kind === "private" && page.now.here && !page.now.removed && page.now.subscribed === true
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("What you share with the members") }
            Note { Layout.fillWidth: true; minor: true; text: (page.now.mine ? qsTr("Whoever you add gets it too.") : qsTr("If somebody is added, you are asked here first.")) + " " + qsTr("Only those get it to whom you are connected directly. They can keep a copy of what they see.") }
            ColumnLayout {
                visible: (page.now.without || []).length > 0
                Layout.fillWidth: true
                Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: qsTr("New in the group, and without it: %1").arg((page.now.without || []).join(", ")) }
                Button { text: qsTr("Share with them too"); onClicked: window.ask("group.sharemore", { id: page.group.id }) }
            }
            Repeater {
                model: page.collections
                ShareRow {
                    required property var modelData
                    Layout.fillWidth: true
                    collection: modelData
                    gives: page.now.gives
                    onChosen: level => window.ask("group.share", { id: page.group.id, folder: modelData.id, kind: level })
                }
            }
        }
        Card {
            visible: page.now.devices.length > 0
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("On my devices") }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("One that is always on should have it, so that you miss nothing. A device without it can still look into it on others.") }
            Repeater {
                model: page.now.devices
                RowLayout {
                    id: row
                    required property var modelData
                    Tick {
                        Layout.fillWidth: true
                        text: window.plain(row.modelData.name)
                        checked: row.modelData.has
                        onToggled: { window.ask("group.carry", { id: page.group.id, key: row.modelData.id, yes: checked, days: 0 }); checked = Qt.binding(() => row.modelData.has) }
                    }
                    ComboBox {
                        readonly property var days: [0, 30, 365, 3650, -1]
                        visible: row.modelData.has
                        Accessible.name: qsTr("How long %1 keeps posts").arg(row.modelData.name)
                        model: [qsTr("As the owner says"), qsTr("A month"), qsTr("A year"), qsTr("Ten years"), qsTr("For good")]
                        currentIndex: Math.max(0, days.indexOf(row.modelData.days))
                        onActivated: i => window.ask("group.carry", { id: page.group.id, key: row.modelData.id, yes: true, days: days[i] })
                    }
                }
            }
        }
        Item { Layout.preferredHeight: 1 }
    }
}
