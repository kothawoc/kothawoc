// Runs editor.qml, which checks the editor.
#include <QGuiApplication>
#include <QKeyEvent>
#include <QQmlApplicationEngine>
#include <QQmlContext>
#include <QWindow>

#include "../rich.h"

// Keys presses them, as somebody at a keyboard does.
class Keys : public QObject {
    Q_OBJECT
public:
    Q_INVOKABLE void press(QWindow *w, int key, int modifiers, const QString &text) {
        QKeyEvent down(QEvent::KeyPress, key, Qt::KeyboardModifiers(modifiers), text), up(QEvent::KeyRelease, key, Qt::KeyboardModifiers(modifiers), text);
        QCoreApplication::sendEvent(w, &down);
        QCoreApplication::sendEvent(w, &up);
    }
};

int main(int argc, char **argv) {
    QGuiApplication app(argc, argv);
    qmlRegisterType<Rich>("PersonalSync", 1, 0, "Rich");
    Keys keys;
    QQmlApplicationEngine engine;
    engine.rootContext()->setContextProperty("keys", &keys);
    engine.load(QUrl::fromLocalFile(argv[1]));
    return engine.rootObjects().isEmpty() ? 1 : app.exec();
}

#include "editor.moc"
