import QtQuick
import QtQuick.Controls
import "../qml"

// « and » are where the selection begins and ends, | is the cursor.
Window {
    id: window
    property int bad: 0
    property string clipboard
    QtObject {
        id: core
        property bool desktop: true
        function call(what, arguments, done) { done("") }
        function pasted() { return window.clipboard }
    }
    Editor { id: editor; width: 500; height: 300 }

    function put(s) {
        const a = s.search(/[«|]/), b = s.includes("»") ? s.indexOf("»") - 1 : a
        editor.text = s.replace(/[«»|]/g, "")
        editor.area.select(a, b)
    }
    function now() {
        const t = editor.text, a = editor.area.selectionStart, b = editor.area.selectionEnd
        return a === b ? t.substring(0, a) + "|" + t.substring(a) : t.substring(0, a) + "«" + t.substring(a, b) + "»" + t.substring(b)
    }
    function check(what, before, after, f) {
        put(before)
        f()
        if (now() !== after) {
            bad++
            console.log("FAIL", what, JSON.stringify(before), "gave", JSON.stringify(now()), "not", JSON.stringify(after))
        }
    }
    function enter() { if (!editor.enter()) editor.area.insert(editor.area.cursorPosition, "\n") }

    Component.onCompleted: {
        const bold = () => editor.around("**"), italic = () => editor.around("*")
        check("bold", "a «word» b", "a **«word»** b", bold)
        check("bold off", "a **«word»** b", "a «word» b", bold)
        check("bold, empty", "a | b", "a **|** b", bold)
        check("bold, empty off", "a **|** b", "a | b", bold)
        check("bold is over", "a **word|** b", "a **word**| b", bold)
        check("italic is over", "a *word|* b", "a *word*| b", italic)
        check("italic in bold, empty", "**word|**", "**word*|***", italic)
        check("spaces stay outside", "a« word »b", "a **«word»** b", bold)
        check("italic in bold", "**«word»**", "***«word»***", italic)
        check("italic off in bold", "***«word»***", "**«word»**", italic)
        check("italic off", "*«word»*", "«word»", italic)
        check("bold in italic", "*«word»*", "***«word»***", bold)
        check("lines", "«one\n\n- two»", "«**one**\n\n- **two**»", bold)
        check("crossed out", "«x»", "~~«x»~~", () => editor.around("~~"))
        check("start of an item", "«- two»", "- **«two»**", bold)
        check("emoji", "«\ud83c\udf75»", "**«\ud83c\udf75»**", bold)

        const list = () => editor.line("list"), number = () => editor.line("number"), head = () => editor.line("#")
        check("list", "on|e", "- one|", list)
        check("list, all", "«one\n\ntwo»", "«- one\n\n- two»", list)
        check("list, part of the lines", "x\no«ne\nt»wo\ny", "x\n«- one\n- two»\ny", list)
        check("list off", "«- one\n- two»", "«one\ntwo»", list)
        check("numbers", "«one\ntwo»", "«1. one\n2. two»", number)
        check("list to numbers", "«- one\n- two»", "«1. one\n2. two»", number)
        check("inner list", "  |one", "  - one|", list)
        check("empty text", "|", "- |", list)
        check("empty line", "a\n|\nb", "a\n- |\nb", list)
        check("first line empty", "|\nb", "- |\nb", list)
        check("heading", "|a", "# a|", head)
        check("smaller", "# |a", "## a|", head)
        check("none", "### a|", "a|", head)
        check("task", "a|", "- [ ] a|", () => editor.line("task"))
        check("quote", "«a\nb»", "«> a\n> b»", () => editor.line("quote"))
        check("negative number", "-3|", "- -3|", list)

        check("enter", "- one|", "- one\n- |", enter)
        check("enter in the middle", "- one| two", "- one\n- | two", enter)
        check("enter ends it", "- one\n- |", "- one\n\n|", enter)
        check("enter, numbers", "9. x|", "9. x\n10. |", enter)
        check("enter, done task", "- [x] a|", "- [x] a\n- [ ] |", enter)
        check("enter, inner", "  * a|", "  * a\n  * |", enter)
        check("enter, text", "one|", "one\n|", enter)
        check("enter, heading", "# a|", "# a\n|", enter)
        check("enter, bold", "**a**|", "**a**\n|", enter)
        check("enter before an item", "|- one", "\n|- one", enter)
        check("enter on an empty first line", "|\na", "\n|\na", enter)

        check("code", "«a»", "`«a»`", editor.code)
        check("code, lines", "«a\nb»", "```\n«a\nb»\n```", editor.code)
        check("code after text", "x «a\nb» y", "x \n```\n«a\nb»\n```\n y", editor.code)
        check("code, whole lines", "«a\nb\n»c", "```\n«a\nb»\n```\nc", editor.code)
        check("link", "«here»", "[here](https://|)", editor.link)
        check("link, empty", "|", "[|](https://)", editor.link)
        check("link from an address", "«https://a.example/x»", "[|](https://a.example/x)", editor.link)
        clipboard = " https://b.example \n"
        check("link, copied", "«here»", "[here](https://b.example)|", editor.link)
        clipboard = "secret words"
        check("nothing else from the clipboard", "|", "[|](https://)", editor.link)

        // A keyboard on the display.
        const typed = x => () => { editor.before = editor.text; editor.area.insert(editor.area.cursorPosition, x); editor.typed() }
        check("typed enter", "- one|", "- one\n- |", typed("\n"))
        check("typed enter with the word", "- |", "- one\n- |", typed("one\n"))
        check("typed enter, last", "- one\n- |", "- one\n\n|", typed("\n"))
        check("typed enter, middle", "1. a|\nb", "1. a\n2. |\nb", typed("\n"))
        check("typed enter, text", "one|", "one\n|", typed("\n"))
        check("typed letter after one", "- a\n|", "- a\nb|", typed("b"))
        check("pasted lines", "|", "- a\n- b\n|", typed("- a\n- b\n"))

        // Undo brings back what was there.
        put("a «word» b")
        bold()
        editor.area.undo()
        if (editor.area.canUndo)
            editor.area.undo()
        if (editor.text !== "a word b") {
            bad++
            console.log("FAIL undo", editor.text)
        }
        console.log(bad ? bad + " bad" : "ok editor")
        Qt.callLater(Qt.exit, bad ? 1 : 0)
    }
}
