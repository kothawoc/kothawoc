// The application: a window, an icon in the tray, and the core that does the
// work. Closing the window leaves the rest running.
#include <QCommandLineParser>
#include <QIcon>
#include <QLibraryInfo>
#include <QLocale>
#include <QPainter>
#include <QQmlApplicationEngine>
#include <QQmlContext>
#include <QQuickStyle>
#include <QQuickWindow>
#include <QRegularExpression>
#include <QTranslator>
#include <QUrl>

#include "core.h"
#include "theme.h"
#ifdef HAVE_SCANNER
#include "scanner.h"
#endif

#ifdef Q_OS_ANDROID
#include <QGuiApplication>
using Application = QGuiApplication;
#else
#include <QApplication>
#include <QMenu>
#include <QSocketNotifier>
#include <QAction>
#include <QSystemTrayIcon>
#include <csignal>
#include <unistd.h>
using Application = QApplication;

static int stopPipe[2];
static void onSignal(int) { [[maybe_unused]] auto n = write(stopPipe[1], "x", 1); }
#endif

// Three linked devices.
static QIcon icon() {
    QIcon out;
    for (int size : {22, 32, 48, 64, 128, 256}) {
        QPixmap p(size, size);
        p.fill(Qt::transparent);
        QPainter g(&p);
        g.setRenderHint(QPainter::Antialiasing);
        g.scale(size / 64.0, size / 64.0);
        const QPointF at[] = {{32, 14}, {13, 48}, {51, 48}};
        g.setPen(QPen(QColor("#4c9a8a"), 6));
        g.drawPolygon(at, 3);
        g.setPen(Qt::NoPen);
        g.setBrush(QColor("#2b7a6b"));
        for (const auto &c : at)
            g.drawEllipse(c, 11, 11);
        g.end();
        out.addPixmap(p);
    }
    return out;
}

// The first language of the user that there is, where the texts themselves are English.
static void translate(QCoreApplication &app) {
    for (const QString &l : QLocale().uiLanguages()) {
        const QString lang = l.section(QRegularExpression("[-_]"), 0, 0);
        if (lang == "en" || lang == "C")
            return;
        auto *own = new QTranslator(&app), *qt = new QTranslator(&app);
        if (!own->load(":/i18n/personalsync_" + lang + ".qm"))
            continue;
        if (qt->load("qtbase_" + lang, QLibraryInfo::path(QLibraryInfo::TranslationsPath))) // its dialogs and menus
            app.installTranslator(qt);
        app.installTranslator(own);
        return;
    }
}

int main(int argc, char **argv) {
#ifndef Q_OS_ANDROID
    // Drivers for video can crash the program, as on computers with AMD's own packages
    // beside Mesa. Videos in posts are small enough to do without.
    for (const char *what : {"QT_FFMPEG_DECODING_HW_DEVICE_TYPES", "QT_FFMPEG_ENCODING_HW_DEVICE_TYPES"})
        if (!qEnvironmentVariableIsSet(what))
            qputenv(what, ",");
#endif
    Application app(argc, argv);
    app.setApplicationName("personalsync");
    app.setApplicationDisplayName("PersonalSync");
    app.setDesktopFileName("personalsync");
    app.setWindowIcon(icon());
    translate(app);

    QVariantMap options;
    bool hidden = false;
#ifdef Q_OS_ANDROID
    QQuickStyle::setStyle("Material");
    qputenv("QT_QUICK_CONTROLS_MATERIAL_THEME", "System"); // light otherwise
#else
    QCommandLineParser cl;
    cl.addHelpOption();
    cl.addOptions({{"profile", "Folder with the profile.", "folder"},
                   {"hidden", "Start in the tray."},
                   {"no-tor", "Do not use Tor."},
                   {"no-apps", "Do not serve mail and calendar programs."},
                   {"tls", "Also accept encrypted connections from programs."}});
    cl.addPositionalArgument("link", "A tel: link, to call that number with a phone.", "[link]");
    cl.process(app);
    // It is only ever a question to the user, as any web page can have such links.
    QString number;
    if (const auto l = cl.positionalArguments(); !l.isEmpty() && l[0].startsWith("tel:", Qt::CaseInsensitive))
        number = QUrl::fromPercentEncoding(l[0].mid(4).toUtf8()).section(';', 0, 0).left(40);
    options["number"] = number;
    options["dir"] = cl.value("profile");
    options["noTor"] = cl.isSet("no-tor");
    options["noApps"] = cl.isSet("no-apps");
    options["tls"] = cl.isSet("tls");
    hidden = cl.isSet("hidden");
#endif

    Core core;
    if (!core.start(options))
        return 0;

    Theme theme;
    QQmlApplicationEngine engine;
#ifdef HAVE_SCANNER
    qmlRegisterType<Scanner>("PersonalSync.Camera", 1, 0, "Scanner");
#endif
    engine.rootContext()->setContextProperty("core", &core);
    engine.rootContext()->setContextProperty("theme", &theme);
#ifdef Q_OS_ANDROID
    engine.rootContext()->setContextProperty("hasTray", true); // SyncService shows notifications
#else
    engine.rootContext()->setContextProperty("hasTray", QSystemTrayIcon::isSystemTrayAvailable());
#endif
    QObject::connect(&engine, &QQmlApplicationEngine::objectCreationFailed, &app, [] { QCoreApplication::exit(1); }, Qt::QueuedConnection);
    engine.loadFromModule("PersonalSync", "Main");
    if (engine.rootObjects().isEmpty())
        return 1;
    auto *window = qobject_cast<QQuickWindow *>(engine.rootObjects().first());
    theme.paint(window);
    auto show = [window] {
        window->show();
        window->raise();
        window->requestActivate();
    };
    QObject::connect(&core, &Core::show, window, show);

#ifndef Q_OS_ANDROID
    QMenu menu;
    QSystemTrayIcon tray(icon());
    const bool hasTray = QSystemTrayIcon::isSystemTrayAvailable();
    menu.addAction(QObject::tr("Open"), window, show);
    QAction *before = menu.addSeparator();
    QList<QAction *> clips; // one for each device that is connected
    QStringList clipsFor;
    menu.addAction(QObject::tr("Quit"), &app, &QCoreApplication::quit);
    tray.setContextMenu(&menu);
    tray.setToolTip("PersonalSync");
    tray.show();
    QObject::connect(&tray, &QSystemTrayIcon::activated, window, [window, show](QSystemTrayIcon::ActivationReason r) {
        if (r == QSystemTrayIcon::Trigger)
            window->isVisible() ? window->hide() : show();
    });
    QObject::connect(&tray, &QSystemTrayIcon::messageClicked, window, show);
    // Without a tray there would be no way back to it.
    app.setQuitOnLastWindowClosed(!hasTray);
    if (hasTray)
        QObject::connect(&core, &Core::note, &tray, [&tray](const QString &from, const QString &title, const QString &text) {
            tray.showMessage(from.isEmpty() ? title : from + ": " + title, text, QSystemTrayIcon::NoIcon);
        });
    QObject::connect(&core, &Core::stateChanged, &tray, [&] {
        int linked = 0;
        QStringList now;
        const auto devices = core.state()["devices"].toList();
        for (const auto &d : devices)
            if (const auto m = d.toMap(); !m["via"].toList().isEmpty()) {
                ++linked;
                now << m["id"].toString() << m["name"].toString();
            }
        if (now != clipsFor) { // not at each change, as the menu may be open
            clipsFor = now;
            qDeleteAll(clips);
            clips.clear();
            for (int i = 0; i < now.size(); i += 2) {
                const QString id = now[i], name = now[i + 1];
                auto *a = new QAction(QObject::tr("Send clipboard to %1").arg(QString(name).replace("&", "&&")), &menu);
                QObject::connect(a, &QAction::triggered, window, [window, id, name] { QMetaObject::invokeMethod(window, "sendClip", Q_ARG(QString, id), Q_ARG(QString, name)); });
                menu.insertAction(before, a);
                clips << a;
            }
        }
        tray.setToolTip(QObject::tr("PersonalSync: %1 of %2 devices connected").arg(linked).arg(devices.size()));
    });
    if (pipe(stopPipe) == 0) {
        auto *n = new QSocketNotifier(stopPipe[0], QSocketNotifier::Read, &app);
        QObject::connect(n, &QSocketNotifier::activated, &app, &QCoreApplication::quit);
        std::signal(SIGTERM, onSignal);
        std::signal(SIGINT, onSignal);
    }
    if (!number.isEmpty())
        emit core.dial(number);
    else if (hidden && hasTray && core.problem().isEmpty())
        return app.exec();
#endif
    show();
    return app.exec();
}
