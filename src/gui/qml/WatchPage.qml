import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PersonalSync

// The screen of another device.
Item {
    id: page
    property string deviceId
    property string name
    readonly property string title: qsTr("Screen of %1").arg(name)
    property bool begun: false
    property string problem: ""
    readonly property bool linked: !!core.state.watching && core.state.watching.id === deviceId

    function connect() {
        problem = ""
        begun = false
        core.call("screen.watch", { id: deviceId }, (r, error) => { begun = !error; problem = error })
    }
    Component.onCompleted: connect()
    Component.onDestruction: { core.stayLit(false); core.call("screen.end", { id: deviceId }) }
    onLinkedChanged: if (!linked && begun) { begun = false; problem = qsTr("It was ended there, or the connection was lost.") }

    readonly property bool hands: linked && core.state.watching.hands === true
    property bool asking: false
    property bool askingSound: false
    function takeSound(yes) {
        askingSound = yes
        core.call("screen.sound", { id: deviceId, yes: yes }, (r, error) => {
            askingSound = false
            if (error)
                window.say(error)
        })
    }
    function takeHands(yes) {
        if (!yes) {
            core.call("control.end", { id: deviceId })
            return
        }
        asking = true
        core.call("control.start", { id: deviceId }, (r, error) => {
            asking = false
            if (error)
                window.say(error)
            else if (core.desktop)
                pad.forceActiveFocus()
            else
                window.say(qsTr("Tap to click, hold for the right button. Two fingers scroll or enlarge. To drag, tap, then touch again and move."))
        })
    }

    Rectangle { anchors.fill: view; visible: page.begun; color: "black" }
    RowLayout {
        id: bar
        visible: page.begun
        anchors { left: parent.left; right: parent.right; bottom: parent.bottom; margins: 6 }
        CheckBox {
            Layout.fillWidth: true
            enabled: !page.asking
            text: page.asking ? qsTr("To be allowed there") : core.desktop ? qsTr("Use the mouse and keyboard there") : qsTr("Control it")
            checked: page.hands
            onToggled: { page.takeHands(checked); checked = Qt.binding(() => page.hands) }
        }
        CheckBox {
            visible: core.state.hasSpeaker === true
            enabled: !page.askingSound
            text: page.askingSound ? qsTr("To be allowed there") : qsTr("Sound")
            checked: page.linked && core.state.watching.sound === true
            onToggled: { page.takeSound(checked); checked = Qt.binding(() => page.linked && core.state.watching.sound === true) }
        }
        Button {
            id: typing
            visible: !core.desktop && page.hands
            checkable: true
            text: qsTr("Keyboard")
            onToggled: if (checked) Qt.callLater(rows.begin)
        }
        Note { minor: true; rightPadding: 6; text: !page.linked ? "" : ({ tor: qsTr("over Tor"), network: qsTr("over the local network"), direct: qsTr("direct"), relay: qsTr("through a relay") })[core.state.watching.way] || "" }
    }
    KeyRows {
        id: rows
        visible: page.begun && typing.visible && typing.checked
        anchors { left: parent.left; right: parent.right; bottom: bar.top; leftMargin: 8; rightMargin: 8 }
        touch: ((core.state.devices || []).find(d => d.id === page.deviceId) || {}).touch === true
        onTyped: event => core.input(page.deviceId, event)
    }
    Item {
        id: view
        anchors { left: parent.left; right: parent.right; top: parent.top; bottom: rows.visible ? rows.top : bar.top; bottomMargin: 6 }
        visible: page.begun
        clip: true
        Accessible.role: Accessible.Graphic
        Accessible.name: page.title

        Item {
            id: board
            width: view.width * touch.zoom
            // The keyboard leaves little room. The picture keeps its width then, and is moved.
            readonly property real wide: picture.size.width > 0 ? view.width * picture.size.height / picture.size.width : 0
            height: (rows.visible ? Math.max(view.height, wide) : view.height) * touch.zoom
            onHeightChanged: touch.settle()
            ScreenView {
                id: picture
                anchors.fill: parent
                Connections { target: core; function onPicture() { picture.take() } }
            }
        }
        Pad {
            id: pad
            anchors.fill: parent
            enabled: core.desktop && page.hands
            deviceId: page.deviceId
            far: picture.size
        }
        TouchScreen {
            id: touch
            anchors.fill: parent
            enabled: !core.desktop && page.begun
            hands: page.hands
            deviceId: page.deviceId
            board: board
            far: picture.size
        }
    }
    // A phone would go dark while somebody watches.
    onBegunChanged: core.stayLit(begun)
    ColumnLayout {
        anchors.centerIn: parent
        width: parent.width - 48
        visible: !page.begun
        spacing: 12
        BusyIndicator { Layout.alignment: Qt.AlignHCenter; visible: page.problem === ""; running: visible }
        Note { Layout.fillWidth: true; horizontalAlignment: Text.AlignHCenter; textFormat: Text.PlainText; text: page.problem || qsTr("Connecting. If %1 asks whether to allow it, somebody has to answer there.").arg(page.name) }
        Button { Layout.alignment: Qt.AlignHCenter; visible: page.problem !== ""; text: qsTr("Try again"); onClicked: page.connect() }
    }
}
