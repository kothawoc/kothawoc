import QtQuick
import QtQuick.Controls
import "../qml"

// Each check starts from Markdown, does something to the formatted text, and looks at the Markdown.
Window {
    id: window
    visible: true
    width: 500
    height: 300
    property int bad: 0
    QtObject {
        id: core
        property bool desktop: true
        function pasted() { return "" }
    }
    Editor { id: editor; width: 500; height: 300 }

    function fail(...l) { bad++; console.log("FAIL", ...l.map(x => typeof x === "string" ? JSON.stringify(x) : x)) }
    function plain() { return editor.area.getText(0, editor.area.length).replace(/\u2029/g, "\n") }
    // on selects what is between « and » in the plain text, or puts the cursor at |.
    function on(s) {
        const a = s.search(/[«|]/), b = s.includes("»") ? s.indexOf("»") - 1 : a
        if (plain() !== s.replace(/[«»|]/g, ""))
            fail("text is", plain(), "not", s)
        editor.area.select(a, b)
    }
    function check(what, before, at, after, f) {
        editor.text = before
        on(at)
        f()
        if (editor.text !== after)
            fail(what, before, "gave", editor.text, "not", after)
    }
    // show is for comparing with what others see: the style of each letter.
    function show(md, text) {
        let out = ""
        for (let i = 0; i < text.length; i++) {
            editor.area.select(i, i + 1)
            const r = editor.rich
            out += /\s/.test(text[i]) ? "" : text[i] + (r.code || r.kind === "block" ? 8 : (r.bold && r.kind !== "heading" ? 1 : 0) + (r.italic ? 2 : 0) + (r.crossed ? 4 : 0))
        }
        console.log("SHOW" + JSON.stringify({ md: md, looks: out }))
    }
    function typed(s) { return () => { for (const c of s) editor.rich.paste(c) } }
    function same(s) { check("same", s, plainOf(s), s, () => {}) }
    function plainOf(s) { editor.text = s; return plain() + "|" }

    // These need a moment in between.
    property var later: [
        ["heading ends", "## one", "one|", "## one\n\\- two", ["\n", "- two"]],
        ["list goes on", "- one", "one|", "- one\n- two", ["\n", "two"]],
        ["list ends", "- one", "one|", "- one\n\ntwo", ["\n", "\n", "two"]],
        ["numbers", "1. one", "one|", "1. one\n2. two", ["\n", "two"]],
        ["tasks", "- [x] one", "one|", "- [x] one\n- [ ] two", ["\n", "two"]],
        ["quote ends", "> one", "one|", "> one\n\ntwo", ["\n", "\n", "two"]],
        ["with the word", "- one", "one|", "- one two\n- x", [" two\n", "x"]],
        ["lines", "one", "one|", "one\ntwo\n\nthree", ["\n", "two", "\n", "\n", "three"]],
        ["typed in bold", "", "|", "a **b *cd*** e", ["a ", "!bold", "b ", "!italic", "c", "d", "!italic", "!bold", " e"]],
        ["off at once", "", "|", "**a** b", ["!bold", "a!bold", " b"]],
        // A keyboard on the display takes words out, and puts them in again as bare text.
        ["put in again", "a **bc** d", "a bc| d", "a **bcx** d", ["~2bcx"]],
        ["space after it", "**bc**", "bc|", "**bc** e", ["!bold", "~2bc ", "e"]],
        ["another word", "**bc**", "bc|", "**xy**", ["~2xy"]],
        ["bold ends", "**a**", "a|", "**a**b", ["!bold", "b"]],
        // With keys: ^ is Enter, & is Shift and Enter, _ is down.
        ["shift, heading", "", "|", "one\n# two", ["#one&two", "=heading"]],
        ["shift, list", "", "|", "- one\n- two\n\nx", ["=list", "#one&two", "#&", "#&", "#x"]],
        ["shift, tasks", "", "|", "- [ ] one\n\nx", ["=task", "#one", "#&", "#&", "#x"]],
        ["heading cut", "# onetwo", "one|two", "# one\nxtwo", ["#^", "#x"]],
        ["above a heading", "a\n# b", "a\n|b", "a\n\n# xb", ["#^", "#x"]],
        ["between headings", "# a\n## b", "a|\nb", "# a\nx\n## b", ["#^", "#x"]],
        ["down from a list", "- a\n- b", "a|\nb", "- a\n- b\n\nx", ["#_", "#_", "#x"]],
        ["down from code", "```\na\n```", "a|", "```\na\n```\nx", ["#_", "#x"]],
        ["down from text", "a", "a|", "ax", ["#_", "#x"]],
        ["code", "```\na\n```", "a|", "```\na\nb\n```", ["\n", "b"]]
    ]
    Timer {
        id: step
        property int test: 0
        property int part: 0
        interval: 5
        repeat: true
        onTriggered: {
            if (test === window.later.length) {
                console.log(window.bad === 0 ? "ok editor" : window.bad + " bad")
                Qt.exit(0)
                return
            }
            const [what, before, at, after, parts] = window.later[test]
            if (part === 0) {
                editor.text = before
                window.on(at)
            }
            if (part < parts.length) {
                const p = parts[part]
                if (p.startsWith("!"))
                    editor.style(p.substring(1))
                else if (p.startsWith("="))
                    editor.line(p.substring(1))
                else if (p.startsWith("#")) {
                    editor.area.forceActiveFocus()
                    for (const c of p.substring(1))
                        keys.press(window, c === "^" || c === "&" ? Qt.Key_Return : c === "_" ? Qt.Key_Down : c.toUpperCase().charCodeAt(0), c === "&" ? Qt.ShiftModifier : 0, c === "^" || c === "&" ? "\r" : c === "_" ? "" : c)
                } else if (p.startsWith("~")) {
                    const at = editor.area.selectionStart
                    editor.rich.composing = true
                    editor.area.remove(at - Number(p[1]), at)
                    editor.rich.insertBare(p.substring(2))
                    editor.rich.composing = false
                } else if (p.includes("!")) { // without a moment between
                    editor.rich.paste(p.split("!")[0])
                    editor.style(p.split("!")[1])
                } else
                    editor.rich.paste(p)
                part++
            } else {
                if (editor.text !== after)
                    window.fail(what, before, "gave", editor.text, "not", after)
                test++
                part = 0
            }
        }
    }

    Component.onCompleted: {
        const bold = () => editor.style("bold"), italic = () => editor.style("italic"), crossed = () => editor.style("crossed"), code = () => editor.style("code")
        const line = (k, n) => () => editor.line(k, n)
        check("bold", "a word b", "a «word» b", "a **word** b", bold)
        check("bold off", "a **word** b", "a «word» b", "a word b", bold)
        check("part of it off", "**one two**", "«one »two", "one **two**", bold)
        check("italic in bold", "**one two**", "one «two»", "**one *two***", italic)
        check("spaces stay outside", "a word b", "a« word »b", "a **word** b", bold)
        check("crossed out", "a word", "a «word»", "a ~~word~~", crossed)
        check("code", "a `*` b", "a * b|", "a `*` b", () => {})
        check("code on", "a x*y b", "a «x*y» b", "a `x*y` b", code)
        check("two lines", "one\ntwo", "«one\ntwo»", "**one**\n**two**", bold)
        check("list", "one\ntwo", "«one\ntwo»", "- one\n- two", line("list"))
        check("list off", "- one\n- two", "«one\ntwo»", "one\ntwo", line("list"))
        check("numbers", "one\ntwo", "«one\ntwo»", "1. one\n2. two", line("number"))
        check("list to numbers", "- one\n- two", "«one\ntwo»", "1. one\n2. two", line("number"))
        check("tasks", "one", "one|", "- [ ] one", line("task"))
        check("quote", "one\ntwo", "«one\ntwo»", "> one\n> two", line("quote"))
        check("heading", "one", "one|", "# one", line("heading"))
        check("smaller heading", "# one", "one|", "### one", line("heading", 3))
        check("out of a list", "- one\n- two", "one\ntwo|", "- one\n\ntwo", line(""))
        check("lines inside a line", "", "|", "one\n# two", () => { editor.rich.paste("one\u2028two"); editor.area.cursorPosition = 5; editor.line("heading") })
        check("heading off", "## one", "one|", "one", line("heading", 2))
        check("heading keeps italic", "a *b*", "a b|", "## a *b*", line("heading", 2))
        check("lines of code", "one\n*two*", "«one\ntwo»", "```\none\ntwo\n```", line("block"))
        check("code off", "```\none\n```", "one|", "one", line("block"))
        check("text after a list", "- one\n\ntwo", "one\ntwo|", "- one\n\ntwo", () => {})
        check("deeper", "- one\n- two", "one\ntwo|", "- one\n    - two", () => editor.rich.deeper(1))
        check("out again", "- one\n    - two", "one\ntwo|", "- one\n- two", () => editor.rich.deeper(-1))
        check("first cannot be deeper", "- one", "one|", "- one", () => editor.rich.deeper(1))
        check("deleted at the start", "- one", "|one", "one", () => { if (!editor.rich.back()) fail("back") })
        check("link", "see here now", "see «here» now", "see [here](https://example.org/a) now", () => editor.rich.setLink("here", "example.org/a"))
        check("link, nothing selected", "see ", "see |", "see [x](https://example.org/%28a%29) y", () => { editor.area.cursorPosition = editor.rich.setLink("x", "https://example.org/(a)"); typed("y")() })
        check("link changed", "[x](https://a.example) y", "x| y", "[z](https://b.example) y", () => { if (editor.rich.link !== "https://a.example") fail(editor.rich.link); editor.rich.setLink("z", "https://b.example") })
        check("link taken away", "[x](https://a.example) y", "x| y", "x y", () => editor.rich.setLink("x", ""))
        check("no such link", "x", "«x»", "x", () => { if (editor.rich.setLink("x", "javascript:alert(1)") !== -1) fail("took it") })
        check("pasted", "a ", "a |", "a \\*b\\*\n- c".replace("- c", "\\- c"), () => editor.rich.paste("*b*\r\n- c"))
        check("undone", "a word", "a «word»", "a word", () => { bold(); editor.area.undo() })

        // What is typed is what others see, whatever signs it has.
        for (const s of ["# no", "- no", "1. no", "> no", "a*b*c", "_x_", "a_b_c", "[x](y)", "<b>", "`x`", "~~x~~", "\\", "&amp;", "---", "```", "    x", "+ x", "https://example.org/a_b_*c*", ":-*", "2 * 3 * 4", "a | b"]) {
            editor.text = ""
            typed(s)()
            const was = plain(), md = editor.text
            editor.text = md
            if (plain().replace(/\u00a0/g, " ") !== was)
                fail("typed", was, "gave", md, "which is", plain())
        }
        for (const s of ["- a\n- b\n    - c\n- d", "1. a\n2. b", "- [x] a\n- [ ] b", "> a\n> b", "## a\nb", "# a\n### b\n###### c", "a\n\n\nb", "**a *b* c** ~~d~~", "- a\n\nb\n\n> c\n\nd"])
            check("same", s, plainOf(s), s, () => {})

        // Anything at all comes back as it was.
        const kinds = ["", "", "list", "number", "task", "quote", "heading", "block"], styles = ["bold", "italic", "crossed", "code"]
        let seed = 7
        const random = n => { seed = (seed * 1103515245 + 12345) % 2147483648; return Math.floor(seed / 65536) % n }
        for (let n = 0; n < 400 && bad < 8; n++) {
            editor.text = ""
            const lines = []
            for (let i = 0; i < 1 + random(5); i++)
                lines.push(Array.from({ length: 1 + random(4) }, () => Array.from({ length: 1 + random(8) }, () => "abcdefgh.,(*_"[random(13)]).join("")).join(" "))
            editor.rich.paste(lines.join("\n"))
            const length = editor.area.length
            for (let i = 0; i < 5; i++) {
                const a = random(length), b = Math.min(length, a + 1 + random(10))
                editor.area.select(a, b)
                if (random(2))
                    editor.style(styles[random(4)])
                else
                    editor.line(kinds[random(kinds.length)], 1 + random(6))
            }
            const md = editor.text, text = plain()
            if (Qt.application.arguments.length > 2)
                window.show(md, text)
            editor.text = md
            if (plain() !== text || editor.text !== md)
                fail("came back differently", md, "as", editor.text, "text", text, plain())
        }
        step.start()
    }
}
