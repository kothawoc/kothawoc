import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// The text messages on a phone: the latest of each thread, or one thread. They
// are asked from the phone each time and not kept here.
Page {
    id: page
    property string deviceId
    property string thread
    property string who
    property string number
    readonly property var device: (core.state.devices || []).find(d => d.id === deviceId) || ({ via: [], texts: false, name: "" })
    readonly property bool may: device.texts === true && device.via.length > 0
    readonly property bool canWrite: thread !== "" && !!device.phone && /^\+?[0-9 ()\/.-]{2,}$/.test(number)
    title: thread ? who : qsTr("Text messages on %1").arg(device.name)
    property var messages: []
    property bool asked: false
    property bool busy: false
    property bool more: false
    property string problem

    // Without a time it asks for the latest ones.
    function load(before) {
        if (busy || !may)
            return
        busy = true
        core.call("texts", { id: deviceId, key: thread, before: before || 0 }, (r, error) => {
            busy = false
            asked = true
            problem = error || ""
            if (error)
                return
            const full = r.length >= 100
            const known = {}
            r.forEach(m => known[m.id] = true)
            const oldest = r.length ? r[r.length - 1].time : 0
            // The new ones replace the same time span, so that nothing is there twice.
            const rest = before ? messages.filter(m => !known[m.id]) : full ? messages.filter(m => !known[m.id] && m.time <= oldest) : []
            const all = rest.concat(r).sort((a, b) => b.time - a.time || Number(b.id) - Number(a.id))
            if (before || messages.length === 0 || !full)
                more = full
            if (JSON.stringify(all) === JSON.stringify(messages))
                return
            const at = list.contentY, end = list.atYEnd || messages.length === 0
            messages = all
            Qt.callLater(() => { if (thread && end) list.positionViewAtBeginning(); else list.contentY = at })
        })
    }
    function send() {
        window.ask("text", { id: deviceId, number: number, text: text.text }, () => { text.clear(); soon.restart() })
    }

    Component.onCompleted: load()
    onMayChanged: load()
    Timer { id: soon; interval: 1500; onTriggered: page.load() }
    Timer { interval: 15000; repeat: true; running: page.visible && window.active; onTriggered: page.load() }

    ListView {
        id: list
        anchors.fill: parent
        clip: true
        spacing: page.thread ? 6 : 0
        header: Item { implicitHeight: 8 }
        // One thread has the latest at the bottom.
        verticalLayoutDirection: page.thread ? ListView.BottomToTop : ListView.TopToBottom
        model: page.messages
        ScrollBar.vertical: ScrollBar {}
        delegate: page.thread ? message : latest
        footer: Item {
            width: list.width
            height: page.more ? earlier.height + 16 : 0
            Button { id: earlier; anchors.centerIn: parent; visible: page.more; enabled: !page.busy; text: qsTr("Earlier ones"); onClicked: page.load(page.messages[page.messages.length - 1].time) }
        }
    }
    Component {
        id: latest
        ItemDelegate {
            required property var modelData
            width: ListView.view.width
            onClicked: window.texts(page.deviceId, modelData)
            contentItem: ColumnLayout {
                spacing: 0
                RowLayout {
                    Note { Layout.fillWidth: true; font.bold: true; wrapMode: Text.NoWrap; elide: Text.ElideRight; textFormat: Text.PlainText; text: modelData.name || modelData.number || qsTr("Unknown number") }
                    Note { minor: true; text: new Date(modelData.time).toLocaleString(Qt.locale(), Locale.ShortFormat) }
                }
                Note { Layout.fillWidth: true; font.bold: modelData.unread === true; wrapMode: Text.NoWrap; elide: Text.ElideRight; textFormat: Text.PlainText; text: (modelData.mine ? qsTr("You: %1") : "%1").arg(modelData.text.split("\n")[0]) }
            }
        }
    }
    Component {
        id: message
        Item {
            id: item
            required property var modelData
            width: ListView.view.width
            implicitHeight: bubble.height
            Rectangle {
                id: bubble
                x: item.modelData.mine ? parent.width - width - 12 : 12
                width: inner.width + 20
                height: inner.height + 14
                radius: 8
                color: item.modelData.mine ? Qt.alpha(palette.highlight, 0.22) : palette.base
                border.color: Qt.alpha(palette.text, 0.15)
                Column {
                    id: inner
                    x: 10
                    y: 7
                    spacing: 3
                    width: Math.min(list.width * 0.8 - 44, Math.max(body.implicitWidth, foot.implicitWidth))
                    Note { id: body; width: parent.width; wrapMode: Text.Wrap; textFormat: Text.PlainText; text: item.modelData.text }
                    Note { id: foot; minor: true; text: new Date(item.modelData.time).toLocaleString(Qt.locale(), Locale.ShortFormat) + (item.modelData.failed ? "  \u00b7  " + qsTr("not sent") : "") }
                }
                TapHandler { acceptedButtons: Qt.RightButton; onTapped: menu.popup() }
                TapHandler { onLongPressed: menu.popup() }
                Menu { id: menu; MenuItem { text: qsTr("Copy"); onTriggered: core.copy(item.modelData.text) } }
            }
        }
    }
    Note {
        anchors.centerIn: parent
        width: parent.width - 64
        horizontalAlignment: Text.AlignHCenter
        visible: page.messages.length === 0
        textFormat: Text.PlainText
        text: page.device.via.length === 0 ? qsTr("%1 is not connected.").arg(page.device.name) : !page.may ? qsTr("The phone does not allow this any more.") : page.problem ? page.problem : page.asked ? qsTr("There are none.") : qsTr("Asking the phone...")
    }

    footer: ToolBar {
        visible: page.canWrite
        RowLayout {
            anchors.left: parent.left
            anchors.right: parent.right
            ScrollView {
                Layout.margins: 6
                Layout.fillWidth: true
                Layout.maximumHeight: 120
                TextArea { id: text; wrapMode: TextEdit.Wrap; textFormat: Text.PlainText; placeholderText: qsTr("Text message"); Accessible.name: placeholderText }
            }
            Button { Layout.rightMargin: 6; text: qsTr("Send"); enabled: text.text.trim() !== ""; onClicked: page.send() }
        }
    }
}
