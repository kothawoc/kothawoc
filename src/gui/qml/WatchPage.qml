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

    Rectangle { anchors.fill: parent; visible: page.begun; color: "black" }
    ScreenView {
        id: view
        anchors.fill: parent
        visible: page.begun
        Accessible.role: Accessible.Graphic
        Accessible.name: page.title
        Connections { target: core; function onPicture() { view.take() } }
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
