// Runs editor.qml, which checks the editor.
#include <QGuiApplication>
#include <QQmlApplicationEngine>

#include "../rich.h"

int main(int argc, char **argv) {
    QGuiApplication app(argc, argv);
    qmlRegisterType<Rich>("PersonalSync", 1, 0, "Rich");
    QQmlApplicationEngine engine;
    engine.load(QUrl::fromLocalFile(argv[1]));
    return engine.rootObjects().isEmpty() ? 1 : app.exec();
}
