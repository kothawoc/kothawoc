// Runs editor.qml, which checks the editor for Markdown.
#include <QGuiApplication>
#include <QQmlApplicationEngine>

int main(int argc, char **argv) {
    QGuiApplication app(argc, argv);
    QQmlApplicationEngine engine;
    engine.load(QUrl::fromLocalFile(argv[1]));
    return engine.rootObjects().isEmpty() ? 1 : app.exec();
}
