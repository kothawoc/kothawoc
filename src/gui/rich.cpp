#include "rich.h"

#include <QFontDatabase>
#include <QRegularExpression>
#include <QTextBlock>
#include <QTextDocument>
#include <QTextDocumentFragment>
#include <QTextList>
#include <QTimer>
#include <QUrl>

namespace {

enum { Bold = 1, Italic = 2, Crossed = 4, Code = 8 };

const QColor tint(128, 128, 128, 45), grey(128, 128, 128); // fit light and dark

QString mono() { return QFontDatabase::systemFont(QFontDatabase::FixedFont).family(); }

int flagsOf(const QTextCharFormat &f) {
    return (f.fontWeight() > QFont::Medium ? Bold : 0) | (f.fontItalic() ? Italic : 0) | (f.fontStrikeOut() ? Crossed : 0) | (f.fontFixedPitch() || f.fontFamilies().toStringList().contains(mono()) ? Code : 0);
}

QTextCharFormat formatOf(int flags, const QString &href = {}) {
    if (flags & Code)
        flags = Code; // no other style inside
    QTextCharFormat f;
    if (flags & Bold)
        f.setFontWeight(QFont::Bold);
    if (flags & Italic)
        f.setFontItalic(true);
    if (flags & Crossed)
        f.setFontStrikeOut(true);
    if (flags & Code) {
        f.setFontFixedPitch(true);
        f.setFontFamilies({mono()});
        f.setBackground(tint);
    }
    if (!href.isEmpty()) {
        f.setAnchor(true);
        f.setAnchorHref(href);
        f.setFontUnderline(true);
        f.setForeground(QColor(0x29, 0x80, 0xb9));
    }
    return f;
}

QString kindOf(const QTextBlock &b) {
    const QTextBlockFormat f = b.blockFormat();
    if (f.headingLevel() > 0)
        return QStringLiteral("heading");
    if (f.hasProperty(QTextFormat::BlockCodeFence) || f.hasProperty(QTextFormat::BlockCodeLanguage) || f.nonBreakableLines())
        return QStringLiteral("block");
    if (f.marker() != QTextBlockFormat::MarkerType::NoMarker)
        return QStringLiteral("task");
    if (const QTextList *l = b.textList())
        return l->format().style() <= QTextListFormat::ListDecimal ? QStringLiteral("number") : QStringLiteral("list");
    if (f.intProperty(QTextFormat::BlockQuoteLevel) > 0)
        return QStringLiteral("quote");
    return {};
}

bool inList(const QString &kind) { return kind == u"list" || kind == u"number" || kind == u"task"; }

int depthOf(const QTextBlock &b) { return b.textList() ? qMax(1, b.textList()->format().indent()) : 0; }

// sizeOf is how much larger the text of a heading is, as where others read it.
int sizeOf(int level) { return qMax(0, 3 - level); }

// dress gives a line its kind, and its text what belongs to that.
void dress(QTextBlock b, const QString &kind, int depth = 1, int level = 1) {
    QTextCursor c(b);
    if (QTextList *l = b.textList())
        l->remove(b);
    QTextBlockFormat f;
    if (kind == u"heading") {
        f.setHeadingLevel(level);
    } else if (kind == u"block") {
        f.setProperty(QTextFormat::BlockCodeFence, QStringLiteral("`"));
        f.setNonBreakableLines(true);
        f.setBackground(tint);
    } else if (kind == u"quote") {
        f.setProperty(QTextFormat::BlockQuoteLevel, 1);
        f.setLeftMargin(16);
    } else if (kind == u"task") {
        f.setMarker(QTextBlockFormat::MarkerType::Unchecked);
    }
    c.setBlockFormat(f);
    if (inList(kind)) {
        const int style = kind == u"number" ? QTextListFormat::ListDecimal : QTextListFormat::ListDisc;
        QTextList *join = nullptr;
        // Goes on with the list above, if items there are as deep.
        for (QTextBlock p = b.previous(); p.isValid() && p.textList(); p = p.previous()) {
            if (depthOf(p) < depth)
                break;
            if (depthOf(p) == depth) {
                if (p.textList()->format().style() == style)
                    join = p.textList();
                break;
            }
        }
        if (join) {
            join->add(b);
        } else {
            QTextListFormat lf;
            lf.setStyle(QTextListFormat::Style(style));
            lf.setIndent(depth);
            c.createList(lf);
        }
    }
    // The text keeps its own formats, but not those of the line before.
    const bool head = kind == u"heading", block = kind == u"block";
    struct Part { int from, to; QTextCharFormat f; };
    QList<Part> parts;
    const bool was = b.charFormat().hasProperty(QTextFormat::FontSizeAdjustment) || b.charFormat().fontFixedPitch();
    for (auto i = b.begin(); !i.atEnd(); ++i) {
        const QTextCharFormat old = i.fragment().charFormat();
        int flags = flagsOf(old);
        if (was && old.hasProperty(QTextFormat::FontSizeAdjustment))
            flags &= ~Bold;
        if (was && b.charFormat().fontFixedPitch())
            flags &= ~Code;
        QTextCharFormat n = formatOf(block ? Code : head ? (flags | Bold) : flags, block ? QString() : old.anchorHref());
        if (head)
            n.setProperty(QTextFormat::FontSizeAdjustment, sizeOf(level));
        if (kind == u"quote" && !n.isAnchor())
            n.setForeground(grey);
        parts.append({i.fragment().position(), i.fragment().position() + i.fragment().length(), n});
    }
    for (const Part &p : std::as_const(parts)) {
        c.setPosition(p.from);
        c.setPosition(p.to, QTextCursor::KeepAnchor);
        c.setCharFormat(p.f);
    }
    QTextCharFormat n = formatOf(block ? Code : head ? Bold : 0);
    if (head)
        n.setProperty(QTextFormat::FontSizeAdjustment, sizeOf(level));
    if (kind == u"quote")
        n.setForeground(grey);
    c.setPosition(b.position());
    c.setBlockCharFormat(n);
}

struct Piece {
    QString text;
    int sign = 0; // 1 if it begins a style, -1 if it ends one
};

// joined puts signs and text together. Signs only count if the characters next to
// them are of the right kind. Where they are not, an invisible one helps.
QString joined(const QList<Piece> &l) {
    const QChar help(0x2060);
    auto space = [](QChar c) { return c.isNull() || c.isSpace(); };
    auto point = [](QChar c) { return c.isPunct() || c.isSymbol(); };
    QString out;
    for (qsizetype i = 0; i < l.size();) {
        if (!l[i].sign) {
            out += l[i++].text;
            continue;
        }
        const int sign = l[i].sign;
        const QChar c = l[i].text[0];
        QString run;
        while (i < l.size() && l[i].sign == sign && l[i].text[0] == c)
            run += l[i++].text;
        while (i < l.size() && l[i].text.isEmpty())
            i++;
        QChar after = i < l.size() ? l[i].text[0] : QChar();
        const bool apart = i < l.size() && l[i].sign && after == c;
        if (apart)
            after = help;
        const QChar before = out.isEmpty() ? QChar() : out.back();
        if (sign < 0 && point(before) && !space(after) && !point(after))
            out += help;
        out += run;
        if (apart || (sign > 0 && point(after) && !space(before) && !point(before)))
            out += help;
    }
    return out;
}

// inlineText writes the text of a line with signs.
QString inlineText(QList<Rich::Char> l, bool head, const QString &next) {
    const qsizetype n = l.size();
    if (head)
        for (Rich::Char &c : l)
            c.flags &= ~Bold;
    for (Rich::Char &c : l)
        if (c.flags & Code)
            c.flags = Code;
    // Signs do not work next to a space.
    for (const int flag : {Bold, Italic, Crossed, Code}) {
        for (qsizetype i = 0; i < n; i++) {
            if (!(l[i].flags & flag))
                continue;
            qsizetype e = i;
            while (e < n && (l[e].flags & flag))
                e++;
            for (qsizetype k = i; k < e && l[k].c.isSpace(); k++)
                l[k].flags &= ~flag;
            for (qsizetype k = e - 1; k >= i && l[k].c.isSpace(); k--)
                l[k].flags &= ~flag;
            i = e;
        }
    }
    // Addresses in the text become links by themselves, and need no signs taken away.
    QString text;
    for (const Rich::Char &c : std::as_const(l))
        text += c.c;
    QList<bool> address(n, false);
    static const QRegularExpression web(QStringLiteral("\\bhttps?://\\S+"));
    for (auto i = web.globalMatch(text); i.hasNext();) {
        const auto m = i.next();
        for (qsizetype k = m.capturedStart(); k < m.capturedEnd(); k++)
            address[k] = true;
    }

    static const QPair<int, QLatin1String> signs[] = {{Crossed, QLatin1String("~~")}, {Bold, QLatin1String("**")}, {Italic, QLatin1String("*")}};
    auto signOf = [&](int flag) { for (const auto &s : signs) if (s.first == flag) return QString(s.second); return QString(); };
    auto length = [&](qsizetype i, int flag) { qsizetype e = i; while (e < n && (l[e].flags & flag) && l[e].href == l[i].href) e++; return e - i; };
    // Signs stay apart from the text at first, see joined.
    QList<Piece> out(1);
    auto write = [&](const QString &s) {
        if (out.last().sign)
            out.append(Piece());
        out.last().text += s;
    };
    QList<int> open;
    auto closeTo = [&](qsizetype size) { while (open.size() > size) out.append({signOf(open.takeLast()), -1}); };
    for (qsizetype i = 0; i < n;) {
        const QString href = l[i].href;
        if (i == 0 || l[i - 1].href != href) {
            closeTo(0);
            if (i > 0 && !l[i - 1].href.isEmpty())
                write(QStringLiteral("](") + l[i - 1].href + ')');
            if (!href.isEmpty())
                write(QStringLiteral("["));
        }
        for (qsizetype k = 0; k < open.size(); k++)
            if (!(l[i].flags & open[k])) {
                closeTo(k);
                break;
            }
        QList<int> add;
        for (const auto &s : signs)
            if ((l[i].flags & s.first) && !open.contains(s.first) && !l[i].c.isSpace())
                add.append(s.first);
        std::stable_sort(add.begin(), add.end(), [&](int a, int b) { return length(i, a) > length(i, b); });
        for (const int f : std::as_const(add)) {
            out.append({signOf(f), 1});
            open.append(f);
        }
        if (l[i].flags & Code) {
            QString s;
            const int flags = l[i].flags;
            while (i < n && l[i].flags == flags && l[i].href == href)
                s += l[i++].c == QChar::LineSeparator ? QChar(' ') : l[i - 1].c;
            QString tick(1, '`');
            while (s.contains(tick))
                tick += QLatin1Char('`');
            const QString pad = s.startsWith('`') || s.endsWith('`') ? QStringLiteral(" ") : QString();
            write(tick + pad + s + pad + tick);
            continue;
        }
        const QChar c = l[i].c;
        const QChar before = i > 0 ? l[i - 1].c : QChar(' '), after = i + 1 < n ? l[i + 1].c : QChar(' ');
        if (c == QChar::LineSeparator) {
            write(next);
        } else {
            bool quote = false;
            if (c == '\\' || c == '`' || c == '[' || c == '<' || (c == ']' && !href.isEmpty()))
                quote = true;
            else if (c == '*' || c == '~')
                quote = l[i].flags || !(before.isSpace() && after.isSpace());
            else if (c == '_')
                quote = !(before.isLetterOrNumber() && after.isLetterOrNumber()) && !(before.isSpace() && after.isSpace());
            else if (c == '&')
                quote = after == '#' || after.isLetter();
            if (quote && !(address[i] && href.isEmpty()))
                write(QStringLiteral("\\"));
            write(c);
        }
        i++;
    }
    closeTo(0);
    if (n > 0 && !l[n - 1].href.isEmpty())
        write(QStringLiteral("](") + l[n - 1].href + ')');
    return joined(out);
}

// guard keeps the start of a line from being read as a list and the like.
QString guard(const QString &s) {
    static const QRegularExpression special(QStringLiteral("^(#{1,6}(?=\\s|$)|[-+*](?=\\s|$)|>|-{3,}|_{3,}|={1,}\\s*$|\\|)"));
    static const QRegularExpression number(QStringLiteral("^(\\d{1,9})([.)](?=\\s|$))"));
    QStringList lines = s.split('\n');
    for (QString &l : lines) {
        qsizetype spaces = 0;
        while (spaces < l.size() && (l[spaces] == ' ' || l[spaces] == '\t'))
            spaces++;
        const QString rest = l.mid(spaces);
        if (rest.isEmpty())
            continue;
        QString r = rest;
        if (special.match(rest).hasMatch())
            r = QLatin1Char('\\') + rest;
        else if (const auto m = number.match(rest); m.hasMatch())
            r = m.captured(1) + QLatin1Char('\\') + rest.mid(m.capturedLength(1));
        l = QString(spaces, QChar::Nbsp) + r; // spaces would mean code
    }
    return lines.join('\n');
}

QString web(const QString &s) {
    QString a = s.trimmed();
    if (a.isEmpty())
        return {};
    static const QRegularExpression scheme(QStringLiteral("^[A-Za-z][A-Za-z0-9+.-]*:"));
    if (!scheme.match(a).hasMatch())
        a = (a.contains('@') && !a.contains('/') ? QStringLiteral("mailto:") : QStringLiteral("https://")) + a;
    const QUrl u(a, QUrl::TolerantMode);
    if (!u.isValid() || (u.scheme() != u"http" && u.scheme() != u"https" && u.scheme() != u"mailto"))
        return {};
    return QString::fromLatin1(u.toEncoded()).replace('(', QLatin1String("%28")).replace(')', QLatin1String("%29"));
}

} // namespace

Rich::Rich(QObject *parent) : QObject(parent) {
    connect(this, &Rich::moved, this, [this] {
        later();
        emit looksChanged();
    });
}

void Rich::setDocument(QQuickTextDocument *d) {
    if (d == m_document)
        return;
    if (doc())
        doc()->disconnect(this);
    m_document = d;
    if (doc())
        connect(doc(), &QTextDocument::contentsChange, this, &Rich::edited);
    emit documentChanged();
}

QTextCursor Rich::cursor() const {
    QTextCursor c(doc());
    const int most = doc()->characterCount() - 1;
    c.setPosition(qBound(0, m_start, most));
    c.setPosition(qBound(0, m_end, most), QTextCursor::KeepAnchor);
    return c;
}

QString Rich::kind() const { return doc() ? kindOf(doc()->findBlock(qMin(here(), doc()->characterCount() - 1))) : QString(); }

int Rich::level() const { return doc() ? doc()->findBlock(qMin(here(), doc()->characterCount() - 1)).blockFormat().headingLevel() : 0; }

bool Rich::has(int flag) const {
    if (!doc())
        return false;
    const QTextCursor c = cursor();
    if (!c.hasSelection()) {
        if (m_next >= 0)
            return m_next & flag;
        const bool head = kindOf(c.block()) == u"heading";
        return (flagsOf(c.charFormat()) & flag) && !(head && flag == Bold);
    }
    // All of the selection has it.
    bool any = false;
    for (QTextBlock b = doc()->findBlock(c.selectionStart()); b.isValid() && b.position() < c.selectionEnd(); b = b.next())
        for (auto i = b.begin(); !i.atEnd(); ++i) {
            const int from = i.fragment().position(), to = from + i.fragment().length();
            if (to <= c.selectionStart() || from >= c.selectionEnd())
                continue;
            any = true;
            if (!(flagsOf(i.fragment().charFormat()) & flag))
                return false;
        }
    return any;
}

void Rich::toggle(const QString &what) {
    const int flag = what == u"bold" ? Bold : what == u"italic" ? Italic : what == u"crossed" ? Crossed : Code;
    QTextCursor c = cursor();
    settle(); // what was written just now has the look from before
    const QString at = kindOf(c.block());
    const bool on = !has(flag);
    if (!c.hasSelection()) {
        if (at == u"block" || (at == u"heading" && flag == Bold))
            return;
        // For what is written next here.
        const int now = m_next >= 0 ? m_next : flagsOf(c.charFormat()) & (at == u"heading" ? ~Bold : ~0);
        m_next = on ? now | flag : now & ~flag;
        m_from = m_to = c.position();
        emit looksChanged();
        return;
    }
    c.beginEditBlock();
    struct Part { int from, to; QTextCharFormat f; };
    QList<Part> parts;
    for (QTextBlock b = doc()->findBlock(c.selectionStart()); b.isValid() && b.position() < c.selectionEnd(); b = b.next()) {
        const QString k = kindOf(b);
        if (k == u"block" || (k == u"heading" && flag == Bold))
            continue;
        for (auto i = b.begin(); !i.atEnd(); ++i) {
            const QTextCharFormat old = i.fragment().charFormat();
            QTextCharFormat f = formatOf(on ? flagsOf(old) | flag : flagsOf(old) & ~flag, old.anchorHref());
            if (k == u"quote" && !f.isAnchor())
                f.setForeground(grey);
            if (old.hasProperty(QTextFormat::FontSizeAdjustment))
                f.setProperty(QTextFormat::FontSizeAdjustment, old.property(QTextFormat::FontSizeAdjustment));
            const int from = qMax(c.selectionStart(), i.fragment().position()), to = qMin(c.selectionEnd(), i.fragment().position() + i.fragment().length());
            if (from < to)
                parts.append({from, to, f});
        }
    }
    QTextCursor w(doc());
    for (const Part &p : std::as_const(parts)) {
        w.setPosition(p.from);
        w.setPosition(p.to, QTextCursor::KeepAnchor);
        w.setCharFormat(p.f);
    }
    c.endEditBlock();
    emit looksChanged();
}

void Rich::line(const QString &kind, int level) {
    const QTextCursor c = cursor();
    QList<QTextBlock> l;
    for (QTextBlock b = doc()->findBlock(c.selectionStart()); b.isValid(); b = b.next()) {
        if (b.position() >= c.selectionEnd() && !l.isEmpty())
            break;
        l.append(b);
    }
    const bool all = std::all_of(l.cbegin(), l.cend(), [&](const QTextBlock &b) { return kindOf(b) == kind && (kind != u"heading" || b.blockFormat().headingLevel() == level); });
    QTextCursor w(doc());
    w.beginEditBlock();
    m_busy = true;
    for (const QTextBlock &b : std::as_const(l))
        dress(b, all ? QString() : kind, inList(kindOf(b)) ? depthOf(b) : 1, level);
    m_busy = false;
    w.endEditBlock();
    emit looksChanged();
}

bool Rich::leave() {
    const QTextCursor c = cursor();
    const QTextBlock last = doc()->lastBlock();
    if (c.hasSelection() || c.block() != last || kindOf(last).isEmpty())
        return false;
    QTextCursor w(doc());
    w.beginEditBlock();
    m_busy = true;
    w.movePosition(QTextCursor::End);
    if (last.length() > 1)
        w.insertBlock();
    dress(w.block(), {});
    m_busy = false;
    w.endEditBlock();
    later();
    emit changed();
    emit looksChanged();
    return true;
}

bool Rich::deeper(int by) {
    const QTextCursor c = cursor();
    bool any = false;
    QTextCursor w(doc());
    w.beginEditBlock();
    for (QTextBlock b = doc()->findBlock(c.selectionStart()); b.isValid() && (!any || b.position() < c.selectionEnd()); b = b.next()) {
        const QString k = kindOf(b);
        if (!inList(k))
            break;
        any = true;
        const int most = b.previous().isValid() && b.previous().textList() ? qMin(6, depthOf(b.previous()) + 1) : 1;
        const int depth = qBound(1, depthOf(b) + by, most);
        const auto mark = b.blockFormat().marker();
        if (depth == depthOf(b))
            continue;
        dress(b, k, depth);
        if (mark == QTextBlockFormat::MarkerType::Checked) {
            QTextBlockFormat f;
            f.setMarker(mark);
            QTextCursor(b).mergeBlockFormat(f);
        }
    }
    w.endEditBlock();
    return any;
}

QString Rich::link() const {
    if (!doc())
        return {};
    int from, to;
    linkRange(&from, &to);
    if (from == to)
        return {};
    QTextCursor c(doc());
    c.setPosition(from + 1);
    return c.charFormat().anchorHref();
}

// linkRange is the whole link that the cursor is in.
void Rich::linkRange(int *from, int *to) const {
    *from = *to = 0;
    const int at = qMin(here(), doc()->characterCount() - 1);
    const QTextBlock b = doc()->findBlock(at);
    QString href;
    for (auto i = b.begin(); !i.atEnd(); ++i) {
        const int s = i.fragment().position(), e = s + i.fragment().length();
        const QString h = i.fragment().charFormat().anchorHref();
        if (!h.isEmpty() && h == href && s == *to) {
            *to = e;
        } else {
            if (!href.isEmpty() && *from <= at && at <= *to)
                return;
            href = h, *from = s, *to = e;
        }
    }
    if (href.isEmpty() || at < *from || at > *to)
        *from = *to = 0;
}

QString Rich::linkText() const {
    QTextCursor c = cursor();
    if (!c.hasSelection()) {
        int from, to;
        linkRange(&from, &to);
        c.setPosition(from);
        c.setPosition(to, QTextCursor::KeepAnchor);
    }
    return c.selection().toPlainText().simplified();
}

int Rich::setLink(const QString &text, const QString &address) {
    QTextCursor c = cursor();
    int from, to;
    linkRange(&from, &to);
    if (!c.hasSelection() && from != to) {
        c.setPosition(from);
        c.setPosition(to, QTextCursor::KeepAnchor);
    }
    const QString href = web(address), shown = text.simplified().isEmpty() ? address.trimmed() : text.simplified();
    if (kindOf(c.block()) == u"block" || (href.isEmpty() && !address.trimmed().isEmpty()))
        return -1;
    c.beginEditBlock();
    const int at = c.selectionStart();
    c.setPosition(at + (c.hasSelection() ? 1 : 0));
    const bool head = kindOf(c.block()) == u"heading";
    const int flags = flagsOf(c.charFormat());
    c = cursor();
    if (!c.hasSelection() && from != to) {
        c.setPosition(from);
        c.setPosition(to, QTextCursor::KeepAnchor);
    }
    QTextCharFormat linked = formatOf(flags, href), plain = formatOf(flags);
    if (head) {
        const int size = sizeOf(c.blockFormat().headingLevel());
        linked.setProperty(QTextFormat::FontSizeAdjustment, size);
        plain.setProperty(QTextFormat::FontSizeAdjustment, size);
    }
    c.insertText(shown, linked);
    // What is written next does not belong to the link.
    const QChar next = doc()->characterAt(c.position());
    if (!href.isEmpty() && next != QChar(' '))
        c.insertText(QStringLiteral(" "), plain);
    else if (!href.isEmpty())
        c.movePosition(QTextCursor::NextCharacter);
    c.endEditBlock();
    return c.position();
}

bool Rich::back() {
    const QTextCursor c = cursor();
    if (c.hasSelection() || !c.atBlockStart() || kindOf(c.block()).isEmpty())
        return false;
    if (kindOf(c.block()) == u"block" && kindOf(c.block().previous()) == u"block")
        return false;
    QTextCursor w(doc());
    w.beginEditBlock();
    dress(c.block(), {});
    w.endEditBlock();
    emit looksChanged();
    return true;
}

// paste takes only the text. Formats, and pictures that would be loaded from
// elsewhere, stay out.
void Rich::paste(const QString &text) {
    QTextCursor c = cursor();
    QString t = text;
    t.replace(QLatin1String("\r\n"), QLatin1String("\n"));
    t.replace(QChar::LineSeparator, '\n'); // would be a line inside a line, which cannot have a kind of its own
    const QTextCharFormat f = c.hasSelection() ? QTextCharFormat() : c.charFormat();
    c.insertText(t, kindOf(c.block()) == u"block" || f.anchorHref().isEmpty() ? c.charFormat() : formatOf(0));
}

void Rich::later() {
    if (!m_later)
        QTimer::singleShot(0, this, [this] { m_later = false; settle(); });
    m_later = true;
}

QList<Rich::Char> Rich::letters() const {
    QList<Char> l;
    for (QTextBlock b = doc()->begin(); b.isValid(); b = b.next()) {
        for (auto i = b.begin(); !i.atEnd(); ++i) {
            const QTextFragment f = i.fragment();
            const Char like{QChar(), flagsOf(f.charFormat()), f.charFormat().anchorHref()};
            for (const QChar c : f.text())
                l.append({c, like.flags, like.href});
        }
        l.append({QChar(QChar::ParagraphSeparator), 0, {}});
    }
    return l;
}

// settle gives what was written its look: the one that was chosen for it or, if a
// keyboard on the display took a word out and put it in again, the one it had.
void Rich::settle() {
    if (!doc() || m_composing)
        return;
    const QList<Char> was = m_letters, now = letters();
    const int cursor = here();
    // What is new ends at the cursor, if it can.
    qsizetype last = 0, first = 0;
    const qsizetype most = qMin(was.size(), now.size());
    while (last < qMin(most, now.size() - cursor) && was[was.size() - 1 - last].c == now[now.size() - 1 - last].c)
        last++;
    while (first < most - last && was[first].c == now[first].c)
        first++;
    const qsizetype end = now.size() - last, before = was.size() - last;
    QTextCursor c(doc());
    bool edit = false;
    auto paint = [&](qsizetype from, qsizetype to, int flags, const QString &href) {
        const QString k = kindOf(doc()->findBlock(from));
        if (k == u"block")
            return;
        if (k == u"heading")
            flags |= Bold;
        QTextCharFormat f = formatOf(flags, href);
        if (k == u"heading")
            f.setProperty(QTextFormat::FontSizeAdjustment, sizeOf(doc()->findBlock(from).blockFormat().headingLevel()));
        if (k == u"quote" && !f.isAnchor())
            f.setForeground(grey);
        if (!edit)
            c.joinPreviousEditBlock();
        edit = true;
        c.setPosition(from);
        c.setPosition(to, QTextCursor::KeepAnchor);
        c.setCharFormat(f);
    };
    for (qsizetype i = m_composed ? 0 : first; i < (m_composed ? now.size() : end) && (m_composed || m_next >= 0); i++) {
        if (now[i].c == QChar::ParagraphSeparator)
            continue;
        Char want = now[i];
        if (i < first)
            want = was[i];
        else if (i >= end)
            want = was[i - now.size() + was.size()];
        else if (m_next >= 0 && i >= m_from)
            want = {now[i].c, m_next, {}};
        else if (m_composed && before > first) // another word in its place
            want = was[before - 1];
        else if (m_composed && first > 0 && was[first - 1].c != QChar::ParagraphSeparator && was[first - 1].href.isEmpty())
            want = was[first - 1];
        if (want.flags != now[i].flags || want.href != now[i].href)
            paint(i, i + 1, want.flags, want.href);
    }
    if (edit)
        c.endEditBlock();
    m_composed = false;
    if (m_next >= 0) {
        if (end > first)
            m_to = qMax(m_from, cursor);
        if (m_start != m_end || cursor < m_from || cursor > m_to)
            m_next = -1;
    }
    m_letters = edit ? letters() : now;
    emit looksChanged();
}

void Rich::edited(int, int, int added) {
    const int blocks = doc()->blockCount(), more = blocks - m_blocks;
    m_blocks = blocks;
    if (m_busy) // nobody should look halfway
        return;
    later();
    emit changed();
    emit looksChanged();
    // A new line, also from a keyboard on the display, which can send the last word with it.
    if (more != 1 || added < 1 || doc()->isRedoAvailable())
        return;
    QTimer::singleShot(0, this, [this, blocks] {
        if (doc() && doc()->blockCount() == blocks && !doc()->isRedoAvailable())
            afterEnter(here() - 1);
    });
}

// afterEnter ends a heading after one line, and the others after an empty one.
void Rich::afterEnter(int at) {
    if (at < 0)
        return;
    const QTextBlock was = doc()->findBlock(at), now = was.next();
    if (!now.isValid() || here() != now.position())
        return;
    const QString k = kindOf(was);
    if (k.isEmpty() || kindOf(now) != k) {
        return;
    }
    QTextCursor w(doc());
    if (k == u"heading") {
        w.joinPreviousEditBlock();
        m_busy = true;
        dress(was.length() <= 1 && now.length() > 1 ? was : now, {}); // what is above it, or below
    } else if (now.length() > 1) {
        return;
    } else if (was.length() <= 1 && (k != u"block" || kindOf(was.previous()) == k)) {
        w.joinPreviousEditBlock();
        m_busy = true;
        w.setPosition(now.position());
        w.deletePreviousChar();
        dress(doc()->findBlock(at), {});
    } else if (k == u"task") {
        w.joinPreviousEditBlock();
        m_busy = true;
        QTextBlockFormat f;
        f.setMarker(QTextBlockFormat::MarkerType::Unchecked);
        QTextCursor(now).mergeBlockFormat(f);
    } else {
        return;
    }
    m_busy = false;
    w.endEditBlock();
    emit looksChanged();
}

QString Rich::markdown() const {
    if (!doc())
        return {};
    QString out, before;
    bool first = true;
    QList<int> numbers;
    for (QTextBlock b = doc()->begin(); b.isValid(); b = b.next()) {
        const QString k = kindOf(b);
        QList<Rich::Char> l;
        for (auto i = b.begin(); !i.atEnd(); ++i) {
            const QTextFragment f = i.fragment();
            for (const QChar c : f.text())
                if (c != QChar::ObjectReplacementCharacter)
                    l.append({c, flagsOf(f.charFormat()), web(f.charFormat().anchorHref())});
        }
        QString s;
        if (k == u"block") {
            for (const Rich::Char &c : std::as_const(l))
                s += c.c == QChar::LineSeparator ? QChar('\n') : c.c;
            if (before != k) {
                // The fence is longer than any in the text.
                QString all;
                for (QTextBlock n = b; n.isValid() && kindOf(n) == k; n = n.next())
                    all += n.text() + '\n';
                m_fence = QStringLiteral("```");
                while (all.contains(m_fence))
                    m_fence += '`';
                s = m_fence + '\n' + s;
            }
            if (kindOf(b.next()) != k)
                s += '\n' + m_fence;
        } else if (inList(k)) {
            const int depth = qMax(1, depthOf(b));
            while (numbers.size() > depth)
                numbers.removeLast();
            while (numbers.size() < depth)
                numbers.append(0);
            if (k != u"number")
                numbers.last() = 0;
            const QString sign = k == u"number" ? QString::number(++numbers.last()) + QStringLiteral(". ")
                : k == u"task" ? (b.blockFormat().marker() == QTextBlockFormat::MarkerType::Checked ? QStringLiteral("- [x] ") : QStringLiteral("- [ ] ")) : QStringLiteral("- ");
            const QString in((depth - 1) * 4, ' ');
            s = in + sign + guard(inlineText(l, false, QStringLiteral("\n"))).replace('\n', '\n' + in + QStringLiteral("    "));
        } else if (k == u"quote") {
            s = QStringLiteral("> ") + guard(inlineText(l, false, QStringLiteral("\n"))).replace('\n', QStringLiteral("\n> "));
        } else if (k == u"heading") {
            s = QString(b.blockFormat().headingLevel(), '#') + ' ' + inlineText(l, true, QStringLiteral(" ")).replace(QRegularExpression(QStringLiteral("(#+\\s*)$")), QStringLiteral("\\\\1"));
        } else {
            s = guard(inlineText(l, false, QStringLiteral("\n")));
        }
        if (!inList(k))
            numbers.clear();
        if (!first) {
            out += '\n';
            // Otherwise the line would go on with what is above it.
            if (k != before && (inList(before) || before == u"quote") && !(inList(before) && inList(k)) && !s.isEmpty())
                out += '\n';
            else if (k == u"number" && before.isEmpty() && !out.endsWith(QLatin1String("\n\n")))
                out += '\n';
        }
        out += s;
        before = k;
        first = false;
    }
    return out;
}

// setMarkdown reads what markdown() wrote, such as a draft.
void Rich::setMarkdown(const QString &s) {
    if (!doc())
        return;
    m_busy = true;
    m_next = -1;
    doc()->clear();
    QTextCursor c(doc());
    dress(c.block(), {});
    static const QRegularExpression item(QStringLiteral("^((?: {4})*)(?:- \\[([ x])\\] |(- )|(\\d+\\. ))(.*)$"));
    static const QRegularExpression head(QStringLiteral("^(#{1,6}) (.*)$")), fence(QStringLiteral("^`{3,}$"));
    QString in, before; // the fence we are in, and the kind above
    bool first = true;
    const QStringList lines = s.split('\n');
    for (qsizetype i = 0; i < lines.size(); i++) {
        QString l = lines[i], k;
        int depth = 1, level = 1;
        bool checked = false;
        if (!in.isEmpty()) {
            if (l == in) {
                in.clear();
                before = QStringLiteral("block");
                continue;
            }
            k = QStringLiteral("block");
        } else if (fence.match(l).hasMatch() && lines.indexOf(l, i + 1) > 0) {
            in = l;
            continue;
        } else if (const auto m = item.match(l); m.hasMatch()) {
            depth = 1 + m.capturedLength(1) / 4;
            k = m.hasCaptured(2) ? QStringLiteral("task") : m.hasCaptured(3) ? QStringLiteral("list") : QStringLiteral("number");
            checked = m.captured(2) == u"x";
            l = m.captured(5);
        } else if (const auto m = head.match(l); m.hasMatch()) {
            k = QStringLiteral("heading");
            level = m.capturedLength(1);
            l = m.captured(2);
        } else if (l.startsWith(QLatin1String("> "))) {
            k = QStringLiteral("quote");
            l = l.mid(2);
        } else if (l.isEmpty() && (inList(before) || before == u"quote" || (before.isEmpty() && !first && i + 1 < lines.size() && lines[i + 1].startsWith(QLatin1String("1. ")))) && i + 1 < lines.size()) {
            before = QStringLiteral("-"); // only there to end what is above
            continue;
        }
        if (!first)
            c.insertBlock();
        dress(c.block(), {});
        if (k == u"block") {
            c.insertText(l, {});
        } else if (!l.isEmpty()) {
            // Addresses have no signs in them, and are links only for those who read it.
            static const QRegularExpression address(QStringLiteral("(?<!\\]\\()\\bhttps?://[^\\s\\]]+"));
            QString text;
            qsizetype done = 0;
            for (auto a = address.globalMatch(l); a.hasNext();) {
                const auto m = a.next();
                text += l.mid(done, m.capturedStart() - done);
                for (const QChar ch : m.captured())
                    text += ch.isLetterOrNumber() || ch.unicode() > 127 ? QString(ch) : ch == '\\' ? QString(ch) : QLatin1Char('\\') + ch;
                done = m.capturedEnd();
            }
            text += l.mid(done);
            QTextDocument one;
            while (text.startsWith(' '))
                text.remove(0, 1);
            while (text.endsWith(' '))
                text.chop(1);
            one.setMarkdown(guard(text), QTextDocument::MarkdownFeatures(QTextDocument::MarkdownDialectGitHub) | QTextDocument::MarkdownNoHTML);
            qsizetype left = 0, right = 0;
            while (left < l.size() && l[left] == ' ')
                left++;
            while (right < l.size() - left && l[l.size() - 1 - right] == ' ')
                right++;
            c.insertText(QString(left, ' '), {});
            for (QTextBlock b = one.begin(); b.isValid(); b = b.next())
                for (auto f = b.begin(); !f.atEnd(); ++f)
                    c.insertText(f.fragment().text().remove(QChar(0x2060)), formatOf(flagsOf(f.fragment().charFormat()), web(f.fragment().charFormat().anchorHref())));
            c.insertText(QString(right, ' '), {});
        }
        dress(c.block(), k, depth, level);
        if (checked) {
            QTextBlockFormat f;
            f.setMarker(QTextBlockFormat::MarkerType::Checked);
            QTextCursor(c.block()).mergeBlockFormat(f);
        }
        c.movePosition(QTextCursor::End);
        before = k;
        first = false;
    }
    doc()->clearUndoRedoStacks();
    m_busy = false;
    m_letters = letters();
    emit changed();
    emit looksChanged();
}
