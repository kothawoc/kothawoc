import QtQuick

// Fingers on the screen of another device: they move and enlarge its picture, and
// use what is on it.
MultiPointTouchArea {
    LayoutMirroring.enabled: false // left is left
    LayoutMirroring.childrenInherit: true
    id: area
    property string deviceId
    property bool hands: false // it may be used, not only seen
    required property Item board // with the picture, which fits into it as large as possible
    property size far // of the picture
    property real zoom: 1

    mouseEnabled: false
    minimumTouchPoints: 1
    maximumTouchPoints: 3

    property var last: ({})      // positions by id
    property int fingers: 0      // the most at the same time
    property string mode: ""     // what they do, once that is clear
    property real began: 0
    property real tapped: 0      // when the last tap ended
    property point first         // where it began
    property real apart: 0       // how far, when the last finger came
    property real way: 0
    property real spot: 0        // where it was last used, from the top of the board; 1 is its end

    function send(e) { core.input(deviceId, e) }
    function place(x, y) {
        const s = far.width > 0 ? Math.min(board.width / far.width, board.height / far.height) : 1
        const w = Math.max(1, far.width * s), h = Math.max(1, far.height * s)
        spot = (y - board.y) / Math.max(1, board.height)
        const at = (v, most) => Math.min(1, Math.max(0, v / most))
        send({ place: [at(x - board.x - (board.width - w) / 2, w), at(y - board.y - (board.height - h) / 2, h)] })
    }
    function shift(x, y) {
        board.x = Math.min(0, Math.max(width - board.width, x))
        board.y = Math.min(0, Math.max(height - board.height, y))
    }
    // enlarge keeps the point under the fingers where it is.
    function enlarge(z, x, y) {
        const f = Math.min(8, Math.max(1, z)) / zoom
        const bx = x - (x - board.x) * f, by = y - (y - board.y) * f
        zoom *= f
        shift(bx, by)
    }
    // settle keeps the place in sight that was last used, when there is more or less room.
    function settle() {
        if (board.height > height && Object.keys(last).length === 0 && hands)
            shift(board.x, height / 2 - spot * board.height)
        else
            shift(board.x, board.y)
    }
    onWidthChanged: settle()
    onHeightChanged: settle()

    // middle is where the fingers are, and how far they are apart.
    function middle() {
        const l = Object.values(last), n = Math.max(1, l.length)
        const x = l.reduce((s, p) => s + p.x, 0) / n, y = l.reduce((s, p) => s + p.y, 0) / n
        return { x: x, y: y, apart: l.reduce((s, p) => s + Math.hypot(p.x - x, p.y - y), 0) / n * 2 }
    }

    Timer {
        id: hold
        interval: 500
        onTriggered: {
            area.mode = "held"
            area.place(area.first.x, area.first.y)
            area.send({ button: "right" })
        }
    }

    onPressed: list => {
        if (Object.keys(last).length === 0) {
            fingers = 0
            way = 0
            mode = ""
            began = Date.now()
            first = Qt.point(list[0].x, list[0].y)
        }
        for (const p of list)
            last[p.pointId] = { x: p.x, y: p.y }
        fingers = Math.max(fingers, Object.keys(last).length)
        apart = middle().apart
        if (hands && fingers === 1)
            hold.restart()
        else
            hold.stop()
    }
    onUpdated: list => {
        const was = middle()
        for (const p of list)
            last[p.pointId] = { x: p.x, y: p.y }
        const is = middle(), dx = is.x - was.x, dy = is.y - was.y
        way += Math.hypot(dx, dy)
        if (mode === "" && fingers === 1 && way > 8) { // a finger is never quite still
            hold.stop()
            mode = hands && began - tapped < 300 ? "drag" : "pan"
            if (mode === "drag") {
                place(first.x, first.y)
                send({ button: "left", down: true })
            }
        } else if (mode === "" && fingers > 1) {
            if (Math.abs(is.apart - apart) > 20)
                mode = "zoom"
            else if (way > 20)
                mode = hands ? "scroll" : "zoom"
        }
        switch (mode) {
        case "drag":
            place(is.x, is.y)
            break
        case "scroll":
            send({ scroll: [-dx * 1.5, -dy * 1.5] })
            break
        case "zoom":
            if (was.apart > 10 && is.apart > 10)
                enlarge(zoom * is.apart / was.apart, is.x, is.y)
            // and as when panning
        case "pan":
            shift(board.x + dx, board.y + dy)
        }
    }
    onReleased: list => done(list, true)
    onCanceled: list => done(list, false)
    function done(list, tap) {
        for (const p of list)
            delete last[p.pointId]
        if (Object.keys(last).length > 0)
            return
        hold.stop()
        if (mode === "drag") {
            send({ button: "left", up: true })
        } else if (tap && mode === "" && Date.now() - began < 500) {
            if (hands) {
                place(first.x, first.y)
                send({ button: ["left", "right", "middle"][fingers - 1] })
            } else if (began - tapped < 300) {
                enlarge(zoom > 1 ? 1 : 2.5, first.x, first.y)
            }
            tapped = fingers === 1 ? Date.now() : 0
        }
    }
}
