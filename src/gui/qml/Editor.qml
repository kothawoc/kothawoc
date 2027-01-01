import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// A place to write text with Markdown: buttons for those who do not know the signs,
// and how others will see it.
GridLayout {
    id: editor
    property alias area: area
    property alias text: area.text
    property string placeholder
    property bool small: false // at the bottom of a page, where the buttons are opened first
    property bool enterSends: false
    property bool open: !small
    property int least: 0 // height
    property int most: 100000
    property string rich // what others see, if there is anything to format
    signal submit()

    readonly property bool beside: !small && width > 640
    columns: beside ? 2 : 1
    columnSpacing: 12
    rowSpacing: 4

    function clear() { area.clear(); rich = "" }
    function look() {
        if (!open || area.text.trim() === "") {
            rich = ""
            return
        }
        const now = area.text
        core.call("markdown", { text: now }, r => { if (now === area.text) rich = r || "" })
    }
    onOpenChanged: look()

    // change puts text in place of a part, and selects from and to.
    function change(start, end, by, from, to) {
        area.remove(start, end)
        area.insert(start, by)
        area.select(from, to)
    }
    // around puts a sign on both sides of what is selected, or takes it away.
    function around(sign) {
        Qt.inputMethod.commit()
        let a = area.selectionStart, b = area.selectionEnd
        const t = area.text, n = sign.length
        // One star is italic, two are bold, three are both.
        const before = /\**$/.exec(t.substring(0, a))[0].length, after = /^\**/.exec(t.substring(b))[0].length
        const has = sign === "*" ? before % 2 && after % 2 : sign === "**" ? before >= 2 && after >= 2 : t.substring(0, a).endsWith(sign) && t.startsWith(sign, b)
        if (has) {
            change(a - n, b + n, t.substring(a, b), a - n, b - n)
            return
        }
        const ends = sign === "*" ? after % 2 : sign === "**" ? after >= 2 : t.startsWith(sign, b)
        if (a === b && ends && t.substring(lineStart(a), a).includes(sign)) { // it was written, and is over
            area.cursorPosition = b + n
            return
        }
        // Signs do not work next to a space, nor across lines.
        const lines = t.substring(a, b).split("\n").map(l => {
            const m = /^(\s*(?:(?:[-*+]|\d+[.)]|>|#+)\s+)?)(.*?)(\s*)$/.exec(l)
            return m[2] || a === b ? m[1] + sign + m[2] + sign + m[3] : l
        })
        const by = lines.join("\n")
        if (lines.length > 1) {
            change(a, b, by, a, a + by.length)
        } else {
            const first = by.indexOf(sign) + n
            change(a, b, by, a + first, a + by.lastIndexOf(sign))
        }
    }
    readonly property var starts: /^(\s*)((?:[-*+] \[[ xX]\]|[-*+]|\d+[.)]|>|#{1,6}) +)?(.*)$/
    function lineStart(i) { return i > 0 ? area.text.lastIndexOf("\n", i - 1) + 1 : 0 }
    // line makes a list and the like of the lines that are selected, or takes that away.
    function line(kind) {
        Qt.inputMethod.commit()
        const t = area.text, a = lineStart(area.selectionStart), none = area.selectionStart === area.selectionEnd
        let b = t.indexOf("\n", area.selectionEnd)
        if (b < 0)
            b = t.length
        const kindOf = s => !s ? "" : /\[/.test(s) ? "task" : /^\d/.test(s) ? "number" : s[0] === ">" ? "quote" : s[0] === "#" ? "#" : "list"
        const all = t.substring(a, b).split("\n").map(l => starts.exec(l)), full = all.filter(m => m[3] !== "" || all.length === 1)
        const has = full.every(m => kindOf(m[2]) === kind)
        let n = 0
        const by = all.map(m => {
            if (m[3] === "" && all.length > 1)
                return m[0]
            n++
            let sign = { list: "- ", task: "- [ ] ", quote: "> ", number: n + ". ", "#": "# " }[kind]
            if (has) // headings become smaller first
                sign = kind === "#" && m[2].trim().length < 3 ? m[2].trim() + "# " : ""
            return m[1] + sign + m[3]
        }).join("\n")
        change(a, b, by, none ? a + by.length : a, a + by.length)
    }
    function code() {
        const t = area.selectedText // has other signs for the ends of lines
        if (!/[\n\u2028\u2029]/.test(t)) {
            around("`")
            return
        }
        const a = area.selectionStart, b = area.selectionEnd, s = area.text.substring(a, b)
        const before = lineStart(a) === a ? "```\n" : "\n```\n", after = b === area.length || s.endsWith("\n") || area.text[b] === "\n" ? "\n```" : "\n```\n"
        const by = before + s.replace(/\n$/, "") + after + (s.endsWith("\n") ? "\n" : "")
        change(a, b, by, a + before.length, a + before.length + s.replace(/\n$/, "").length)
    }
    function link() {
        Qt.inputMethod.commit()
        const a = area.selectionStart, b = area.selectionEnd, s = area.text.substring(a, b).replace(/\n/g, " ")
        if (/^https?:\/\/\S+$/.test(s)) {
            change(a, b, "[](" + s + ")", a + 1, a + 1)
            return
        }
        const copied = core.pasted().trim(), to = /^https?:\/\/[^\s()]+$/.test(copied) ? copied : "https://"
        const by = "[" + s + "](" + to + ")"
        if (s === "")
            change(a, b, by, a + 1, a + 1)
        else // the address is still to be written
            change(a, b, by, to === copied ? a + by.length : a + by.length - 1, to === copied ? a + by.length : a + by.length - 1)
    }
    // enter goes on with a list. It ends with an empty item.
    function enter() {
        const at = area.selectionStart, t = area.text, a = lineStart(at)
        const m = starts.exec(t.substring(a, at))
        if (!m || !m[2] || m[2][0] === "#")
            return false
        if (m[3].trim() === "") {
            // Without an empty line, what follows would belong to the last item.
            const by = a > 1 && area.text[a - 2] !== "\n" ? "\n" : ""
            change(a, at, by, a + by.length, a + by.length)
            return true
        }
        const sign = m[2].replace(/^\d+/, n => Number(n) + 1).replace(/\[[xX]\]/, "[ ]")
        const by = "\n" + m[1] + sign
        change(at, area.selectionEnd, by, at + by.length, at + by.length)
        return true
    }

    // typed looks for an Enter of a keyboard on the display, which comes as text.
    property string before
    function typed() {
        const t = area.text, at = area.cursorPosition, was = before
        before = t
        const more = t.length - was.length
        if (more < 1 || more > 50 || area.selectedText !== "" || t[at - 1] !== "\n")
            return
        // Only what was added just here counts, and not several lines that were pasted.
        const added = t.substring(at - more, at)
        if (at < more || added.indexOf("\n") !== more - 1 || was !== t.substring(0, at - more) + t.substring(at))
            return
        const m = starts.exec(t.substring(lineStart(at - 1), at - 1))
        if (m && m[2] && m[2][0] !== "#") {
            area.remove(at - 1, at)
            enter()
            before = area.text
        }
    }

    Flickable {
        visible: editor.open
        Layout.fillWidth: true
        Layout.columnSpan: editor.columns
        implicitHeight: bar.implicitHeight
        contentWidth: bar.implicitWidth
        clip: true
        boundsBehavior: Flickable.StopAtBounds
        flickableDirection: Flickable.HorizontalFlick
        Row {
            id: bar
            component Tool: ToolButton {
                property string name
                property string keys
                focusPolicy: Qt.NoFocus // the selection, and the keyboard of a phone, stay
                enabled: area.enabled
                width: Math.max(implicitHeight, implicitWidth)
                Accessible.name: name
                ToolTip.visible: hovered
                ToolTip.delay: 600
                ToolTip.text: keys && core.desktop ? name + " (" + keys + ")" : name
            }
            Tool { text: "B"; font.bold: true; name: qsTr("Bold"); keys: "Ctrl+B"; onClicked: editor.around("**") }
            Tool { text: "I"; font.italic: true; name: qsTr("Italic"); keys: "Ctrl+I"; onClicked: editor.around("*") }
            Tool { text: "S"; font.strikeout: true; name: qsTr("Crossed out"); onClicked: editor.around("~~") }
            Tool { text: "H"; name: qsTr("Heading"); onClicked: editor.line("#") }
            Tool { text: "\u2022"; name: qsTr("List"); onClicked: editor.line("list") }
            Tool { text: "1."; name: qsTr("Numbered list"); onClicked: editor.line("number") }
            Tool { text: "\u2713"; name: qsTr("List of tasks"); onClicked: editor.line("task") }
            Tool { text: "\u201c"; name: qsTr("Quote"); onClicked: editor.line("quote") }
            Tool { text: "<>"; name: qsTr("Code"); onClicked: editor.code() }
            Tool { text: qsTr("Link"); name: qsTr("Link"); keys: "Ctrl+K"; onClicked: editor.link() }
        }
    }
    RowLayout {
        Layout.fillWidth: true
        Layout.preferredWidth: 1
        Layout.alignment: Qt.AlignTop
        ToolButton { visible: editor.small; enabled: area.enabled; focusPolicy: Qt.NoFocus; checkable: true; checked: editor.open; text: "Aa"; Accessible.name: qsTr("Formatting"); ToolTip.visible: hovered; ToolTip.text: Accessible.name; onToggled: editor.open = checked }
        ScrollView {
            Layout.fillWidth: true
            Layout.minimumHeight: editor.least
            Layout.maximumHeight: editor.most
            background: Rectangle { visible: core.desktop; color: palette.base; border.color: area.activeFocus ? palette.highlight : Qt.alpha(palette.text, 0.25); radius: 3 } // Android has its own
            TextArea {
                id: area
                wrapMode: TextEdit.Wrap
                textFormat: TextEdit.PlainText
                placeholderText: editor.placeholder
                Accessible.name: editor.placeholder
                onTextChanged: {
                    soon.restart()
                    if (!core.desktop)
                        Qt.callLater(editor.typed)
                }
                Keys.onPressed: event => {
                    const ctrl = (event.modifiers & ~Qt.KeypadModifier) === Qt.ControlModifier
                    if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
                        // On a phone, Enter makes a new line.
                        if (editor.enterSends && core.desktop && !(event.modifiers & Qt.ShiftModifier))
                            editor.submit()
                        else if (!editor.enter())
                            return
                    } else if (ctrl && event.key === Qt.Key_B) {
                        editor.around("**")
                    } else if (ctrl && event.key === Qt.Key_I) {
                        editor.around("*")
                    } else if (ctrl && event.key === Qt.Key_K) {
                        editor.link()
                    } else {
                        return
                    }
                    event.accepted = true
                }
            }
        }
    }
    Timer { id: soon; interval: 150; onTriggered: editor.look() }
    ScrollView {
        id: seen
        visible: editor.open && editor.rich !== ""
        Layout.fillWidth: true
        Layout.preferredWidth: 1
        Layout.alignment: Qt.AlignTop
        Layout.maximumHeight: editor.most
        contentWidth: availableWidth
        ColumnLayout {
            width: seen.availableWidth
            Note { minor: true; text: qsTr("Others see:") }
            Note { Layout.fillWidth: true; textFormat: Text.RichText; text: editor.rich; linkColor: palette.link; onLinkActivated: link => window.follow(link) }
        }
    }
}
