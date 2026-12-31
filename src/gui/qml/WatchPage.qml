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

        Pad {
            id: pad
            anchors.fill: parent
            enabled: page.hands
            deviceId: page.deviceId
            far: view.size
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
