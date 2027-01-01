import QtQuick

// The mouse and keyboard, for the screen of another device.
MouseArea {
    LayoutMirroring.enabled: false // left is left
    LayoutMirroring.childrenInherit: true
    id: pad
    property string deviceId
    property size far // of the screen there; it fits into this as large as possible
    hoverEnabled: enabled
    acceptedButtons: Qt.LeftButton | Qt.RightButton | Qt.MiddleButton
    readonly property var names: ({ [Qt.LeftButton]: "left", [Qt.RightButton]: "right", [Qt.MiddleButton]: "middle" })
    readonly property real scale: far.width > 0 ? Math.min(width / far.width, height / far.height) : 1
    function send(e) { core.input(deviceId, e) }
    function place(m) {
        const w = far.width * scale, h = far.height * scale
        send({ place: [(m.x - (width - w) / 2) / Math.max(1, w), (m.y - (height - h) / 2) / Math.max(1, h)] })
    }
    onPositionChanged: m => place(m)
    function held(m) {
        return [[Qt.ControlModifier, "ctrl"], [Qt.ShiftModifier, "shift"], [Qt.AltModifier, "alt"]].filter(l => m & l[0]).map(l => l[1])
    }
    onPressed: m => { forceActiveFocus(); place(m); send({ button: names[m.button], down: true, mods: held(m.modifiers) }) }
    onReleased: m => { place(m); send({ button: names[m.button], up: true }) }
    onCanceled: send({ release: true })
    onWheel: w => send({ scroll: [-w.angleDelta.x / 8, -w.angleDelta.y / 8], mods: held(w.modifiers) })

    readonly property var keys: ({
        [Qt.Key_Return]: "enter", [Qt.Key_Enter]: "enter", [Qt.Key_Backspace]: "backspace", [Qt.Key_Tab]: "tab", [Qt.Key_Backtab]: "tab",
        [Qt.Key_Escape]: "escape", [Qt.Key_Delete]: "delete", [Qt.Key_Insert]: "insert", [Qt.Key_Home]: "home", [Qt.Key_End]: "end",
        [Qt.Key_Left]: "left", [Qt.Key_Right]: "right", [Qt.Key_Up]: "up", [Qt.Key_Down]: "down", [Qt.Key_PageUp]: "pageup", [Qt.Key_PageDown]: "pagedown"
    })
    // Characters go as they are, so that the keyboard layouts need not be the same.
    Keys.onPressed: event => {
        if (!enabled)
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
