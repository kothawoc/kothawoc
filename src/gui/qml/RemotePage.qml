import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// This device as touchpad and keyboard of another device.
Item {
    id: page
    property var device: ({})
    readonly property string title: device.name || ""
    property bool ready: false
    property string problem: ""
    readonly property bool touch: device.touch === true
    readonly property var now: (core.state.devices || []).find(d => d.id === device.id) || ({})
    readonly property bool linked: now.controlled === true
    readonly property var far: now.far
    property bool slides: false // with large buttons for a talk
    readonly property bool lit: ready && slides
    onLitChanged: core.stayLit(lit)

    function connect() {
        problem = ""
        core.call("control.start", { id: device.id }, (r, error) => { ready = !error; problem = error })
    }
    function leave() { core.call("control.end", { id: device.id }) }
    Component.onCompleted: connect()
    Component.onDestruction: { core.stayLit(false); leave() }
    // It goes on by itself if the connection comes back soon.
    onLinkedChanged: {
        if (linked) {
            ready = true
            problem = ""
        } else if (ready) {
            ready = false
            problem = qsTr("It was ended there, or the connection was lost.")
        }
    }

    function send(event) { if (ready) core.input(device.id, event) }

    component Key: Button {
        property string name
        Layout.fillWidth: true
        Layout.preferredWidth: 10
        padding: 4
        leftPadding: 2
        rightPadding: 2
        font.pixelSize: 13
        focusPolicy: Qt.NoFocus // the keyboard stays open
        autoRepeat: true
        onClicked: page.send({ key: name })
    }

    component BigKey: Key {
        Layout.fillHeight: true
        font.pixelSize: 20
        autoRepeat: false // or a slide is passed over
    }

    ColumnLayout {
        anchors.centerIn: parent
        width: parent.width - 48
        visible: !page.ready
        spacing: 12
        BusyIndicator { Layout.alignment: Qt.AlignHCenter; visible: page.problem === ""; running: visible }
        Note { Layout.fillWidth: true; horizontalAlignment: Text.AlignHCenter; textFormat: Text.PlainText; text: page.problem || qsTr("Connecting. If %1 asks whether to allow it, answer there.").arg(page.title) }
        Button { Layout.alignment: Qt.AlignHCenter; visible: page.problem !== ""; text: qsTr("Try again"); onClicked: page.connect() }
    }

    ColumnLayout {
        anchors.fill: parent
        anchors.margins: 8
        visible: page.ready
        spacing: 6

        Rectangle {
            Layout.fillWidth: true
            Layout.fillHeight: true
            radius: 8
            color: "transparent"
            border.color: "#888888"
            Note {
                anchors.centerIn: parent
                width: mouse.enabled ? Math.min(parent.width, mouse.far.width * mouse.scale) - 30 : parent.width - 40
                horizontalAlignment: Text.AlignHCenter
                minor: true
                text: !core.desktop ? tap : page.touch ? qsTr("Move, click and type here. The right button goes back, the middle one to the home screen. Ctrl and the wheel zoom.") : qsTr("Move, click and type here.")
                readonly property string tap: qsTr("Tap to click, with two fingers for the right button. Two fingers scroll. Tap, then touch again and move, to drag.")
            }
            Rectangle {
                visible: mouse.enabled
                anchors.centerIn: parent
                width: mouse.far.width * mouse.scale
                height: mouse.far.height * mouse.scale
                color: "transparent"
                border.color: mouse.activeFocus ? "#3d8b63" : "#888888"
                radius: 4
            }
            Pad {
                id: mouse
                anchors.fill: parent
                anchors.margins: 6
                enabled: core.desktop && page.ready
                visible: enabled
                deviceId: page.device.id || ""
                far: page.far ? Qt.size(page.far[0], page.far[1]) : Qt.size(16, 9)
            }
            MultiPointTouchArea {
                id: pad
                mouseEnabled: !core.desktop // which has the one below
                anchors.fill: parent
                minimumTouchPoints: 1
                maximumTouchPoints: 3
                property int fingers: 0   // the most at the same time
                property real way: 0      // moved since the first touched
                property real began: 0
                property real tapped: 0   // when the last tap ended
                property bool dragging: false
                property var last: ({})   // positions by id

                function points() { return touchPoints.filter(p => p.pressed) }
                onPressed: list => {
                    if (Object.keys(last).length === 0) {
                        fingers = 0
                        way = 0
                        began = Date.now()
                    }
                    for (const p of list)
                        last[p.pointId] = { x: p.x, y: p.y }
                    fingers = Math.max(fingers, Object.keys(last).length)
                }
                onUpdated: list => {
                    let dx = 0, dy = 0
                    for (const p of list) {
                        const l = last[p.pointId]
                        if (l) {
                            dx += p.x - l.x
                            dy += p.y - l.y
                        }
                        last[p.pointId] = { x: p.x, y: p.y }
                    }
                    const n = Object.keys(last).length
                    dx /= n
                    dy /= n
                    const d = Math.hypot(dx, dy)
                    way += d
                    if (way < 6) // a finger is never quite still
                        return
                    if (fingers > 1) {
                        page.send({ scroll: [-dx * 1.5, -dy * 1.5] })
                        return
                    }
                    if (!dragging && began - tapped < 300) {
                        dragging = true
                        page.send({ button: "left", down: true })
                    }
                    const f = 1.2 + Math.min(d / 8, 2.5) // faster goes further
                    page.send({ move: [dx * f, dy * f] })
                }
                onReleased: list => done(list, true)
                onCanceled: list => done(list, false)
                function done(list, tap) {
                    for (const p of list)
                        delete last[p.pointId]
                    if (Object.keys(last).length > 0)
                        return
                    if (dragging) {
                        dragging = false
                        page.send({ button: "left", up: true })
                    } else if (tap && way < 6 && Date.now() - began < 300) {
                        page.send({ button: ["left", "right", "middle"][fingers - 1] })
                        if (fingers === 1)
                            tapped = Date.now()
                    }
                }
            }
        }

        TabBar {
            Layout.fillWidth: true
            visible: !page.touch
            onCurrentIndexChanged: page.slides = currentIndex === 1
            TabButton { text: qsTr("Keys"); focusPolicy: Qt.NoFocus }
            TabButton { text: qsTr("Slides"); focusPolicy: Qt.NoFocus }
        }
        ColumnLayout {
            visible: page.slides
            Layout.fillHeight: false
            spacing: 6
            RowLayout {
                Layout.fillHeight: false
                Layout.preferredHeight: Math.max(120, page.height * 0.35)
                BigKey { name: "pageup"; text: qsTr("Previous"); Layout.preferredWidth: 10 }
                BigKey { name: "pagedown"; text: qsTr("Next"); Layout.preferredWidth: 20; highlighted: true }
            }
            RowLayout {
                Key { name: "f5"; text: qsTr("Start"); autoRepeat: false }
                Key { name: "b"; text: qsTr("Black"); autoRepeat: false; Accessible.name: qsTr("Black screen, and back") }
                Key { name: "escape"; text: qsTr("End"); autoRepeat: false }
                Button {
                    id: clock
                    property int seconds: 0
                    Layout.fillWidth: true
                    Layout.preferredWidth: 10
                    padding: 4
                    focusPolicy: Qt.NoFocus
                    font.pixelSize: 13
                    checkable: true
                    text: Math.floor(seconds / 60) + ":" + String(seconds % 60).padStart(2, "0")
                    Accessible.name: qsTr("Clock, %1").arg(text)
                    property real since: 0
                    onCheckedChanged: { since = Date.now(); seconds = 0 }
                    Timer { running: clock.checked; repeat: true; interval: 500; onTriggered: clock.seconds = (Date.now() - clock.since) / 1000 }
                }
            }
        }
        KeyRows {
            visible: !page.slides
            Layout.fillWidth: true
            touch: page.touch
            onTyped: event => page.send(event)
        }
        RowLayout {
            visible: !page.slides
            Key { name: "previous"; text: qsTr("Prev"); Accessible.name: qsTr("Previous track") }
            Key { name: "play"; text: qsTr("Play"); Accessible.name: qsTr("Play or pause") }
            Key { name: "next"; text: qsTr("Next"); Accessible.name: qsTr("Next track") }
            Key { name: "mute"; text: qsTr("Mute") }
            Key { name: "quieter"; text: qsTr("Vol \u2212") }
            Key { name: "louder"; text: qsTr("Vol +") }
        }
    }
}
