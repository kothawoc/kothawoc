import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import PersonalSync

// A place to write text with formatting, which looks as others will see it. What it
// gives is Markdown.
ColumnLayout {
    id: editor
    property alias area: area
    property alias rich: rich
    property alias text: rich.markdown
    property string placeholder
    property bool small: false // at the bottom of a page, where the buttons are opened first
    property bool enterSends: false
    property bool open: !small
    property int least: 0 // height
    property int most: 100000
    // A phone's keyboard keeps the last word until it is finished.
    readonly property bool empty: text.trim() === "" && area.preeditText === ""
    signal submit()

    spacing: 4

    // finished is the text with that word.
    function finished() { Qt.inputMethod.commit(); return text }
    function clear() { rich.markdown = "" }

    // style is for what is selected, or else for what is typed next.
    function style(what) {
        Qt.inputMethod.commit()
        rich.toggle(what)
    }
    function line(kind) {
        Qt.inputMethod.commit()
        rich.line(kind)
    }
    function link() {
        Qt.inputMethod.commit()
        const copied = core.pasted().trim()
        name.text = rich.linkText()
        address.text = rich.link || (/^https?:\/\/\S+$/.test(name.text) ? name.text : /^https?:\/\/\S+$/.test(copied) ? copied : "")
        ask.from = area.selectionStart
        ask.to = area.selectionEnd
        ask.open()
    }

    Rich {
        id: rich
        document: area.textDocument
        position: area.cursorPosition
        start: area.selectionStart
        end: area.selectionEnd
        composing: area.inputMethodComposing
    }

    Flickable {
        visible: editor.open
        Layout.fillWidth: true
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
                property bool on
                focusPolicy: Qt.NoFocus // the selection, and the keyboard of a phone, stay
                enabled: area.enabled
                width: Math.max(implicitHeight, implicitWidth)
                checked: on
                Accessible.name: name
                ToolTip.visible: hovered
                ToolTip.delay: 600
                ToolTip.text: keys && core.desktop ? name + " (" + keys + ")" : name
            }
            Tool { text: "B"; font.bold: true; name: qsTr("Bold"); keys: "Ctrl+B"; on: rich.bold; enabled: area.enabled && rich.kind !== "heading" && rich.kind !== "block"; onClicked: editor.style("bold") }
            Tool { text: "I"; font.italic: true; name: qsTr("Italic"); keys: "Ctrl+I"; on: rich.italic; onClicked: editor.style("italic") }
            Tool { text: "S"; font.strikeout: true; name: qsTr("Crossed out"); on: rich.crossed; onClicked: editor.style("crossed") }
            Tool { text: "H"; name: qsTr("Heading"); on: rich.kind === "heading"; onClicked: editor.line("heading") }
            Tool { text: "\u2022"; name: qsTr("List"); on: rich.kind === "list"; onClicked: editor.line("list") }
            Tool { text: "1."; name: qsTr("Numbered list"); on: rich.kind === "number"; onClicked: editor.line("number") }
            Tool { text: "\u2713"; name: qsTr("List of tasks"); on: rich.kind === "task"; onClicked: editor.line("task") }
            Tool { text: "\u201c"; name: qsTr("Quote"); on: rich.kind === "quote"; onClicked: editor.line("quote") }
            Tool { text: "<>"; name: qsTr("Code"); on: rich.code && rich.kind !== "block"; enabled: area.enabled && rich.kind !== "block"; onClicked: editor.style("code") }
            Tool { text: "{ }"; name: qsTr("Lines of code"); on: rich.kind === "block"; onClicked: editor.line("block") }
            Tool { text: qsTr("Link"); name: qsTr("Link"); keys: "Ctrl+K"; on: rich.link !== ""; enabled: area.enabled && rich.kind !== "block"; onClicked: editor.link() }
        }
    }
    RowLayout {
        Layout.fillWidth: true
        ToolButton { visible: editor.small; enabled: area.enabled; focusPolicy: Qt.NoFocus; checkable: true; checked: editor.open; text: "Aa"; Accessible.name: qsTr("Formatting"); ToolTip.visible: hovered; ToolTip.text: Accessible.name; onToggled: editor.open = checked }
        ScrollView {
            Layout.fillWidth: true
            Layout.minimumHeight: editor.least
            Layout.maximumHeight: editor.most
            background: Rectangle { visible: core.desktop; color: palette.base; border.color: area.activeFocus ? palette.highlight : Qt.alpha(palette.text, 0.25); radius: 3 } // Android has its own
            TextArea {
                id: area
                wrapMode: TextEdit.Wrap
                textFormat: TextEdit.RichText
                placeholderText: editor.placeholder
                Accessible.name: editor.placeholder
                Keys.onShortcutOverride: event => event.accepted = event.matches(StandardKey.Paste)
                Keys.onPressed: event => {
                    const ctrl = (event.modifiers & ~Qt.KeypadModifier) === Qt.ControlModifier
                    if ((event.key === Qt.Key_Return || event.key === Qt.Key_Enter) && editor.enterSends && core.desktop && !(event.modifiers & Qt.ShiftModifier)) {
                        editor.submit() // on a phone, Enter makes a new line
                    } else if (event.matches(StandardKey.Paste)) {
                        rich.paste(core.pasted())
                    } else if (event.key === Qt.Key_Backspace && rich.back()) {
                        // the line has lost its kind
                    } else if (event.key === Qt.Key_Tab && !ctrl && rich.deeper(1)) {
                        // in a list
                    } else if (event.key === Qt.Key_Backtab && rich.deeper(-1)) {
                        // out again
                    } else if (ctrl && event.key === Qt.Key_B) {
                        editor.style("bold")
                    } else if (ctrl && event.key === Qt.Key_I) {
                        editor.style("italic")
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

    Dialog {
        id: ask
        property int from
        property int to
        parent: Overlay.overlay
        anchors.centerIn: parent
        width: Math.min(parent ? parent.width - 32 : 400, 400)
        modal: true
        title: qsTr("Link")
        standardButtons: Dialog.Ok | Dialog.Cancel
        onOpened: (name.text === "" ? name : address).forceActiveFocus()
        onAccepted: {
            area.forceActiveFocus()
            area.select(from, to)
            const at = rich.setLink(name.text, address.text)
            if (at >= 0)
                area.cursorPosition = at
        }
        contentItem: ColumnLayout {
            TextField { id: name; Layout.fillWidth: true; placeholderText: qsTr("Text"); Accessible.name: placeholderText }
            TextField { id: address; Layout.fillWidth: true; placeholderText: qsTr("Address"); Accessible.name: placeholderText; inputMethodHints: Qt.ImhUrlCharactersOnly; onAccepted: ask.accept() }
        }
    }
}
