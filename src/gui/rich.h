#pragma once
#include <QObject>
#include <QPointer>
#include <QQuickTextDocument>
#include <QTextCursor>
#include <QtQml/qqmlregistration.h>

// Rich lets people format text on the screen, and gives it as Markdown.
class Rich : public QObject {
    Q_OBJECT
    QML_ELEMENT
    Q_PROPERTY(QQuickTextDocument *document READ document WRITE setDocument NOTIFY documentChanged)
    Q_PROPERTY(int position MEMBER m_position NOTIFY moved)
    Q_PROPERTY(int start MEMBER m_start NOTIFY moved)
    Q_PROPERTY(int end MEMBER m_end NOTIFY moved)
    Q_PROPERTY(bool composing READ composing WRITE setComposing NOTIFY moved) // a word is not finished, and not in the document yet
    Q_PROPERTY(QString markdown READ markdown WRITE setMarkdown NOTIFY changed)
    Q_PROPERTY(QString kind READ kind NOTIFY looksChanged) // of the line with the cursor
    Q_PROPERTY(int level READ level NOTIFY looksChanged) // of the heading there, or 0
    Q_PROPERTY(QString link READ link NOTIFY looksChanged)
    Q_PROPERTY(bool bold READ bold NOTIFY looksChanged)
    Q_PROPERTY(bool italic READ italic NOTIFY looksChanged)
    Q_PROPERTY(bool crossed READ crossed NOTIFY looksChanged)
    Q_PROPERTY(bool code READ code NOTIFY looksChanged)

public:
    struct Char {
        QChar c;
        int flags;
        QString href;
    };
    explicit Rich(QObject *parent = nullptr);
    QQuickTextDocument *document() const { return m_document; }
    void setDocument(QQuickTextDocument *d);
    bool composing() const { return m_composing; }
    void setComposing(bool yes) {
        m_composing = yes;
        m_composed = true;
        emit moved();
    }
    QString markdown() const;
    void setMarkdown(const QString &s);
    QString kind() const;
    int level() const;
    QString link() const;
    bool bold() const { return has(1); }
    bool italic() const { return has(2); }
    bool crossed() const { return has(4); }
    bool code() const { return has(8); }

    // toggle changes what is selected: "bold", "italic", "crossed" or "code".
    Q_INVOKABLE void toggle(const QString &what);
    // line makes the selected lines "heading", "list", "number", "task", "quote", "block" or, if they are that already, plain.
    // The level is that of a heading.
    Q_INVOKABLE void line(const QString &kind, int level = 1);
    // leave makes a plain line below the last one, if that is not plain. It tells whether it did.
    Q_INVOKABLE bool leave();
    // deeper moves items of a list in, or out.
    Q_INVOKABLE bool deeper(int by);
    // setLink gives the selection, or the link at the cursor, an address. It returns where the cursor belongs.
    Q_INVOKABLE int setLink(const QString &text, const QString &address);
    Q_INVOKABLE QString linkText() const;
    // back is for the key that deletes, at the start of a line with a kind.
    Q_INVOKABLE bool back();
    Q_INVOKABLE void paste(const QString &text);
    Q_INVOKABLE void insertBare(const QString &text) { cursor().insertText(text, {}); } // for tests

signals:
    void documentChanged();
    void moved();
    void changed();
    void looksChanged();

private:
    QTextDocument *doc() const { return m_document ? m_document->textDocument() : nullptr; }
    QTextCursor cursor() const;
    // The selection is right also when the position is not yet, such as after the text was replaced.
    int here() const { return m_start == m_end ? m_start : m_position; }
    bool has(int flag) const;
    void linkRange(int *from, int *to) const;
    void edited(int, int, int added);
    void afterEnter(int at);
    void later();
    void settle();
    QList<Char> letters() const;
    QPointer<QQuickTextDocument> m_document;
    int m_position = 0, m_start = 0, m_end = 0;
    int m_next = -1, m_from = 0, m_to = 0; // styles for what is typed, and where that is
    int m_blocks = 1;
    QList<Char> m_letters; // when nothing was being written
    bool m_composing = false, m_composed = false, m_later = false;
    bool m_busy = false;
    mutable QString m_fence;
};
