#include "core.h"

#include <QClipboard>
#include <QCoreApplication>
#include <QDesktopServices>
#include <QDir>
#include <QFile>
#include <QGuiApplication>
#include <QJSEngine>
#include <QJsonDocument>
#include <QJsonArray>
#include <QJsonObject>
#include <QNetworkInterface>
#include <QStandardPaths>
#include <QTimer>
#include <QUrl>
#include <QtQml>

#include "libselfgroup.h"

static QByteArray encode(const QVariantMap &m) {
    return QJsonDocument(QJsonObject::fromVariantMap(m)).toJson(QJsonDocument::Compact);
}

Core::~Core() {
    if (m_running)
        sg_stop();
}

bool Core::start(const QVariantMap &options) {
    QVariantMap o = options;
#ifdef Q_OS_ANDROID
    m_networks = networks();
    o["networks"] = m_networks;
    auto *timer = new QTimer(this);
    connect(timer, &QTimer::timeout, this, &Core::sendNetworks);
    timer->start(10000);
#endif
    char *error = sg_start(encode(o).data(), &Core::receive, this);
    if (error) {
        const QString text = QString::fromUtf8(error);
        sg_free(error);
        if (text == "shown")
            return false;
        m_problem = text;
        emit problemChanged();
        return true;
    }
    m_running = true;
    refresh();
    return true;
}

// Called from any thread.
void Core::receive(void *self, const char *json) {
    QByteArray copy(json);
    auto *core = static_cast<Core *>(self);
    QMetaObject::invokeMethod(core, [core, copy] { core->handle(copy); }, Qt::QueuedConnection);
}

void Core::handle(const QByteArray &json) {
    const QJsonObject o = QJsonDocument::fromJson(json).object();
    const QString event = o["event"].toString();
    if (event == "changed") {
        refresh();
        emit changed();
        return;
    }
    if (event == "show") {
        emit show();
        return;
    }
    if (event == "stopped") {
        m_problem = tr("It has stopped because of a problem. Details are in the file \"log\" in the profile folder.");
        emit problemChanged();
        return;
    }
    const int id = o["call"].toInt();
    const QString error = o["error"].toString();
    if (id == 0) { // the answer to refresh
        m_asked = false;
        if (error.isEmpty()) {
            m_state = o["result"].toObject().toVariantMap();
            emit stateChanged();
        }
        if (m_again)
            refresh();
        return;
    }
    QJSValue done = m_waiting.take(id);
    if (!done.isCallable())
        return;
    QJSEngine *engine = qjsEngine(this);
    if (!engine)
        return;
    const QJSValue r = done.call({engine->toScriptValue(o["result"].toVariant()), QJSValue(error)});
    if (r.isError())
        qWarning() << "error in answer:" << r.toString();
}

// Asks for the state. If there are many changes, one is asked for at a time.
void Core::refresh() {
    m_again = m_asked;
    if (m_asked)
        return;
    m_asked = true;
    sg_call(encode({{"do", "state"}, {"call", 0}}).data());
}

void Core::call(const QString &what, const QVariantMap &arguments, const QJSValue &done) {
    QVariantMap r = arguments;
    r["do"] = what;
    r["call"] = m_next;
    m_waiting.insert(m_next++, done);
    sg_call(encode(r).data());
}

QStringList Core::networks() {
    QStringList out;
    for (const auto &i : QNetworkInterface::allInterfaces())
        if (i.flags() & QNetworkInterface::IsUp)
            for (const auto &a : i.addressEntries()) {
                QHostAddress ip = a.ip();
                ip.setScopeId({});
                out << ip.toString() + "/" + QString::number(a.prefixLength());
            }
    return out;
}

void Core::sendNetworks() {
    const QStringList now = networks();
    if (now == m_networks || !m_running)
        return;
    m_networks = now;
    sg_networks(QJsonDocument(QJsonArray::fromStringList(now)).toJson(QJsonDocument::Compact).data());
}

void Core::copy(const QString &text) { QGuiApplication::clipboard()->setText(text); }
QString Core::pasted() const { return QGuiApplication::clipboard()->text(); }
void Core::openFolder(const QString &path) { QDesktopServices::openUrl(QUrl::fromLocalFile(path)); }

bool Core::scanner() const {
#ifdef HAVE_SCANNER
    return true;
#else
    return false;
#endif
}

bool Core::desktop() const {
#ifdef Q_OS_ANDROID
    return false;
#else
    return true;
#endif
}

static QString autostartFile() {
    return QStandardPaths::writableLocation(QStandardPaths::GenericConfigLocation) + "/autostart/selfgroup.desktop";
}

bool Core::autostart() const { return QFile::exists(autostartFile()); }

void Core::setAutostart(bool on) {
    if (on) {
        QDir().mkpath(QFileInfo(autostartFile()).path());
        QFile f(autostartFile());
        QString path = QCoreApplication::applicationFilePath();
        path.replace('\\', "\\\\\\\\").replace('"', "\\\\\"").replace('`', "\\\\`").replace('$', "\\\\$").replace('%', "%%");
        if (f.open(QIODevice::WriteOnly | QIODevice::Truncate))
            f.write("[Desktop Entry]\nType=Application\nName=Selfgroup\nExec=\"" + path.toUtf8() + "\" --hidden\n"
                    "X-KDE-autostart-after=panel\nX-GNOME-Autostart-Delay=5\n"); // the tray must be there
    } else {
        QFile::remove(autostartFile());
    }
    emit autostartChanged();
}
