// Checks that what the core says is found in the table, with a translation
// that puts everything in brackets.
#include <QCoreApplication>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QTranslator>

#include "../coretexts.h"

struct Brackets : QTranslator {
    QString translate(const char *, const char *text, const char *, int) const override {
        if (qstrcmp(text, "%1 is larger than %2 MB") == 0)
            return "[%2 MB < %1]";
        return "[" + QString::fromUtf8(text) + "]";
    }
    bool isEmpty() const override { return false; }
};

static int wrong = 0;
static void check(const QString &got, const QString &want) {
    if (got != want) {
        wrong++;
        qWarning().noquote() << "got" << got << "instead of" << want;
    }
}

int main(int argc, char **argv) {
    QCoreApplication app(argc, argv);
    // Without a translation nothing may change.
    for (const QString s : {"", "fetching: login refused: no", "a%2b is larger than 100 MB", "x: that file is gone\ntoo large", "something else"})
        check(coreText(s), s);
    Brackets b;
    app.installTranslator(&b);
    check(coreText(""), "");
    check(coreText("something else"), "something else");
    check(coreText("dial tcp: lookup x: no such host"), "dial tcp: lookup x: no such host");
    check(coreText("no answer"), "[no answer]");
    check(coreText("no answers"), "no answers");
    check(coreText("My (phone) is not connected"), "[My (phone) is not connected]");
    // Values are not looked at.
    check(coreText("a%2<b>.txt is larger than 100 MB"), "[100 MB < a%2<b>.txt]");
    check(coreText("no answer is not connected"), "[no answer is not connected]");
    check(coreText("there already is an account \"too large\""), "[there already is an account \"too large\"]");
    // But errors in errors are.
    check(coreText("fetching: login refused: NO %1 [AUTH]"), "[fetching: [login refused: NO %1 [AUTH]]]");
    check(coreText("photo.jpg: that file is gone\nb: too large"), "photo.jpg: [that file is gone]\nb: [too large]");
    check(coreText("Waiting for Tor to start (35%)"), "[Waiting for Tor to start (35%)]");
    check(coreText("locked: the system's key store is needed, or the recovery code (why)"), "[locked: the system's key store is needed, or the recovery code (why)]");
    check(coreNote("Ann wants to connect"), "[Ann wants to connect]");
    check(coreNote("a.txt\nIt is with your downloads."), "[a.txt\nIt is with your downloads.]");
    check(coreNote("too large"), "too large"); // somebody may have written that
    check(coreNote("9 % left."), "[9 % left.]");
    const auto state = QJsonDocument::fromJson(R"({"name":"too large","pair":{"phase":"join","text":"Connecting"},"ports":{"a":{"problem":"no answer"}},"list":[{"text":"no answer","problem":"too large"},"no answer"]})").object();
    const auto want = QJsonDocument::fromJson(R"({"name":"too large","pair":{"phase":"join","text":"[Connecting]"},"ports":{"a":{"problem":"[no answer]"}},"list":[{"text":"no answer","problem":"[too large]"},"no answer"]})").object();
    check(QJsonDocument(coreProblems(state).toObject()).toJson(), QJsonDocument(want).toJson());
    check(QJsonDocument(coreProblems(QJsonObject{{"a", 1}}).toObject()).toJson(QJsonDocument::Compact), "{\"a\":1}");
    qInfo() << (wrong ? "failed" : "ok");
    return wrong ? 1 : 0;
}
