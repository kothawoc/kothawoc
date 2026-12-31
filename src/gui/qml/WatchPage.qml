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
    Component.onDestruction: core.call("screen.end", { id: deviceId })
    onLinkedChanged: if (!linked && begun) { begun = false; problem = qsTr("It was ended there, or the connection was lost.") }

    readonly property bool hands: linked && core.state.watching.hands === true
    property bool asking: false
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
            else
                pad.forceActiveFocus()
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
            text: page.asking ? qsTr("Somebody has to allow it there") : qsTr("Use the mouse and keyboard there")
            checked: page.hands
            onToggled: { page.takeHands(checked); checked = Qt.binding(() => page.hands) }
        }
        Note { minor: true; rightPadding: 6; text: !page.linked ? "" : ({ tor: qsTr("over Tor"), network: qsTr("over the local network"), direct: qsTr("direct"), relay: qsTr("through a relay") })[core.state.watching.way] || "" }
    }
    ScreenView {
        id: view
        anchors { left: parent.left; right: parent.right; top: parent.top; bottom: bar.top; bottomMargin: 6 }
        visible: page.begun
        Accessible.role: Accessible.Graphic
        Accessible.name: page.title
        Connections { target: core; function onPicture() { view.take() } }

        MouseArea {
            id: pad
            anchors.fill: parent
            enabled: page.hands
            hoverEnabled: enabled
            acceptedButtons: Qt.LeftButton | Qt.RightButton | Qt.MiddleButton
            readonly property var names: ({ [Qt.LeftButton]: "left", [Qt.RightButton]: "right", [Qt.MiddleButton]: "middle" })
            readonly property real scale: view.size.width > 0 ? Math.min(width / view.size.width, height / view.size.height) : 1
            function send(e) { core.input(page.deviceId, e) }
            function place(m) {
                const w = view.size.width * scale, h = view.size.height * scale
                send({ place: [(m.x - (width - w) / 2) / Math.max(1, w), (m.y - (height - h) / 2) / Math.max(1, h)] })
            }
            onPositionChanged: m => place(m)
            onPressed: m => { forceActiveFocus(); place(m); send({ button: names[m.button], down: true }) }
            onReleased: m => { place(m); send({ button: names[m.button], up: true }) }
            onCanceled: send({ release: true })
            onWheel: w => send({ scroll: [-w.angleDelta.x / 8, -w.angleDelta.y / 8] })

            readonly property var keys: ({
                [Qt.Key_Return]: "enter", [Qt.Key_Enter]: "enter", [Qt.Key_Backspace]: "backspace", [Qt.Key_Tab]: "tab", [Qt.Key_Backtab]: "tab",
                [Qt.Key_Escape]: "escape", [Qt.Key_Delete]: "delete", [Qt.Key_Insert]: "insert", [Qt.Key_Home]: "home", [Qt.Key_End]: "end",
                [Qt.Key_Left]: "left", [Qt.Key_Right]: "right", [Qt.Key_Up]: "up", [Qt.Key_Down]: "down", [Qt.Key_PageUp]: "pageup", [Qt.Key_PageDown]: "pagedown"
            })
            // Characters go as they are, so that the keyboard layouts need not be the same.
            Keys.onPressed: event => {
                if (!page.hands)
                    return
                const m = event.modifiers, mods = []
                let key = keys[event.key] || (event.key >= Qt.Key_F1 && event.key <= Qt.Key_F12 ? "f" + (event.key - Qt.Key_F1 + 1) : "")
                if (m & Qt.ControlModifier) mods.push("ctrl")
                if (m & Qt.AltModifier) mods.push("alt")
                if (m & Qt.MetaModifier) mods.push("super")
                if (key === "" && mods.length > 0 && !(m & Qt.GroupSwitchModifier) && event.key > 32 && event.key < 127)
                    key = String.fromCharCode(event.key).toLowerCase()
                if (key !== "") {
                    if (m & Qt.ShiftModifier) mods.push("shift")
                    send({ key: key, mods: mods })
                } else if (event.text !== "" && event.text >= " ") {
                    send({ text: event.text })
                } else {
                    return
                }
                event.accepted = true
            }
        }
    }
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
