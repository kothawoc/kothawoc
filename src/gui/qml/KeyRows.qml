import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// Typing on another device, with the keys that phones do not have.
ColumnLayout {
    LayoutMirroring.enabled: false // left is left
    LayoutMirroring.childrenInherit: true
    id: keys
    property bool touch: false // it is a phone
    signal typed(var event)
    spacing: 6

    function begin() { field.forceActiveFocus() }
    function key(name) {
        const mods = []
        for (const b of [ctrl, alt, shift, meta]) {
            if (b.checked)
                mods.push(b.name)
            b.checked = false // for one key only
        }
        typed({ key: name, mods: mods })
    }
    readonly property bool held: ctrl.checked || alt.checked || shift.checked || meta.checked

    component Key: Button {
        property string name
        Layout.fillWidth: true
        Layout.preferredWidth: 10
        padding: 4
        leftPadding: 2
        rightPadding: 2
        font.pixelSize: 13
        focusPolicy: Qt.NoFocus // the keyboard stays open
        autoRepeat: !checkable
        onClicked: if (!checkable) keys.key(name)
    }

    TextField {
        id: field
        Layout.fillWidth: true
        placeholderText: qsTr("Type here")
        Accessible.name: placeholderText
        // What is typed goes there at once, so the phone must not learn or correct it.
        inputMethodHints: Qt.ImhNoPredictiveText | Qt.ImhSensitiveData | Qt.ImhNoAutoUppercase
        property string before: ""
        onTextEdited: {
            let n = 0
            while (n < before.length && n < text.length && before[n] === text[n])
                n++
            // Not in the middle of a character of two parts.
            if (n > 0 && /[\uD800-\uDBFF]/.test(text[n - 1] || ""))
                n--
            for (const c of before.substring(n))
                keys.typed({ key: "backspace" })
            const more = text.substring(n)
            if (more !== "") {
                if (keys.held && Array.from(more).length === 1)
                    keys.key(more)
                else
                    keys.typed({ text: more })
            }
            before = text
        }
        onAccepted: { keys.key("enter"); text = ""; before = "" }
        Keys.onPressed: event => {
            const names = { [Qt.Key_Backspace]: "backspace", [Qt.Key_Tab]: "tab", [Qt.Key_Up]: "up", [Qt.Key_Down]: "down" }
            if (event.key in names && (event.key !== Qt.Key_Backspace || text === "")) {
                keys.key(names[event.key])
                event.accepted = true
            }
        }
    }
    RowLayout {
        Key { id: ctrl; name: "ctrl"; text: "Ctrl"; checkable: true }
        Key { id: alt; name: "alt"; text: "Alt"; checkable: true }
        Key { id: shift; name: "shift"; text: qsTr("Shift"); checkable: true }
        Key { id: meta; name: "super"; text: qsTr("Super"); checkable: true }
        Key { name: "super"; text: qsTr("Menu") }
    }
    RowLayout {
        visible: keys.touch
        Key { name: "escape"; text: qsTr("Back") }
        Key { name: "super"; text: qsTr("Home") }
        Button { Layout.fillWidth: true; Layout.preferredWidth: 10; focusPolicy: Qt.NoFocus; text: qsTr("Recent apps"); onClicked: keys.typed({ button: "forward" }) }
    }
    RowLayout {
        Key { name: "escape"; text: "Esc" }
        Key { name: "tab"; text: "Tab" }
        Key { name: "backspace"; text: qsTr("Bksp"); Accessible.name: qsTr("Backspace") }
        Key { name: "delete"; text: qsTr("Del") }
        Key { name: "enter"; text: qsTr("Enter") }
    }
    RowLayout {
        Key { name: "left"; text: "\u2190"; Accessible.name: qsTr("Left") }
        Key { name: "up"; text: "\u2191"; Accessible.name: qsTr("Up") }
        Key { name: "down"; text: "\u2193"; Accessible.name: qsTr("Down") }
        Key { name: "right"; text: "\u2192"; Accessible.name: qsTr("Right") }
        Key { name: "pageup"; text: qsTr("PgUp") }
        Key { name: "pagedown"; text: qsTr("PgDn") }
    }
}
