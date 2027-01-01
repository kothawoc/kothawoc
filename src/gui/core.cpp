#include "core.h"
#include "coretexts.h"

#include <QBuffer>
#include <QClipboard>
#include <QImage>
#include <QCoreApplication>
#include <QDesktopServices>
#include <QDateTime>
#include <QDir>
#include <QThread>
#include <QUuid>
#include <QFile>
#include <QMimeData>
#include <QGuiApplication>
#include <QPermissions>
#include <QScreen>
#include <QJSEngine>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QStandardPaths>
#include <QUrl>
#include <QtQml>

#include <algorithm>

#include "libkothawoc.h"

#ifdef Q_OS_ANDROID
#include <QCoreApplication>
#include <QJniObject>
#else
#include <QFileDialog>
#endif

static QByteArray encode(const QVariantMap &m) {
    return QJsonDocument(QJsonObject::fromVariantMap(m)).toJson(QJsonDocument::Compact);
}

Core::~Core() {
#ifdef Q_OS_ANDROID
    sg_detach();
#else
    if (m_started)
        sg_stop();
#endif
}

bool Core::start(const QVariantMap &options) {
#ifdef Q_OS_ANDROID
    // SyncService has it in a process of its own.
    char *error = sg_connect((QStandardPaths::writableLocation(QStandardPaths::CacheLocation) + "/run/window").toUtf8().data(), &Core::receive, this);
#else
    char *error = sg_start(encode(options).data(), &Core::receive, this);
#endif
    if (error) {
        const QString text = QString::fromUtf8(error);
        sg_free(error);
        if (text == "shown")
            return false;
        m_started = true; // it can still be unlocked
        setProblem(text);
        return true;
    }
    m_started = true;
    refresh();
    watchClipboard();
    watchScreens();
    return true;
}

// For window systems that let a program in the background see it. The core uses
// the desktop's clipboard manager otherwise.
void Core::watchClipboard() {
#ifndef Q_OS_ANDROID
    connect(QGuiApplication::clipboard(), &QClipboard::dataChanged, this, [this] {
        const auto devices = m_state["devices"].toList();
        const bool shared = std::any_of(devices.begin(), devices.end(), [](const QVariant &d) { return d.toMap()["clipboard"].toBool(); });
        const QMimeData *data = shared ? QGuiApplication::clipboard()->mimeData() : nullptr;
        // Password managers set this.
        if (!data || !data->hasText() || data->data("x-kde-passwordManagerHint") == "secret")
            return;
        call("clipboard.changed", {{"text", data->text()}});
    });
#endif
}

// On Wayland the core cannot find out how large the screens are.
void Core::watchScreens() {
#ifndef Q_OS_ANDROID
    const auto tell = [this] {
        QJsonArray all;
        for (const QScreen *s : QGuiApplication::screens()) {
            const QRect g = s->geometry();
            all.append(QJsonArray{g.x(), g.y(), g.width(), g.height()});
        }
        call("screens", {{"screens", all}});
    };
    const auto watch = [this, tell](QScreen *s) { connect(s, &QScreen::geometryChanged, this, tell); };
    connect(qApp, &QGuiApplication::screenAdded, this, [watch, tell](QScreen *s) { watch(s); tell(); });
    connect(qApp, &QGuiApplication::screenRemoved, this, tell, Qt::QueuedConnection); // once it is gone from the list
    for (QScreen *s : QGuiApplication::screens())
        watch(s);
    tell();
#endif
}

static const QString licenceFiles = QStringLiteral(":/licences/");

QStringList Core::licences() const {
    QStringList names;
    for (const QString &f : QDir(licenceFiles).entryList({"*.txt"}, QDir::Files, QDir::Name | QDir::IgnoreCase))
        names << f.chopped(4);
    return names;
}

QStringList Core::licence(const QString &name) const {
    QFile f(licenceFiles + name + ".txt");
    return f.open(QIODevice::ReadOnly) ? QString::fromUtf8(f.readAll()).split('\n') : QStringList();
}

void Core::sendFiles(const QString &device, const QList<QUrl> &files) {
    QStringList paths;
    for (const QUrl &u : files)
        if (u.isLocalFile())
            paths << u.toLocalFile();
    if (paths.isEmpty())
        return;
    const int id = m_next;
    call("file.send", {{"id", device}, {"files", paths}});
    m_sending.insert(id);
}

QJsonArray Core::described(const QStringList &paths) const {
    QJsonArray out;
    for (const QString &p : paths) {
        const QFileInfo i(p);
        out << QJsonObject{{"path", p}, {"name", i.fileName()}, {"size", i.size()}};
    }
    return out;
}

QJsonArray Core::filesOf(const QList<QUrl> &files) {
    QStringList paths;
    for (const QUrl &u : files)
        if (u.isLocalFile() && QFileInfo(u.toLocalFile()).isFile())
            paths << u.toLocalFile();
    if (paths.size() < files.size())
        emit said(tr("Only files on this device can be added, not folders or addresses."));
    return described(paths);
}

void Core::giveChosen(const QStringList &paths) {
    const QJSValue r = m_chosen.call({qjsEngine(this)->toScriptValue(described(paths))});
    if (r.isError())
        qWarning() << "choosing files:" << r.toString();
}

#ifdef Q_OS_ANDROID
// What other apps give can only be read here, and only for a while, so it is copied.
void Core::chosen(const QList<QUrl> &files) {
    QDir folder(QStandardPaths::writableLocation(QStandardPaths::CacheLocation) + "/chosen");
    for (const auto &old : folder.entryInfoList(QDir::Dirs | QDir::NoDotAndDotDot))
        if (old.lastModified().secsTo(QDateTime::currentDateTime()) > 24 * 3600)
            QDir(old.filePath()).removeRecursively();
    auto *t = QThread::create([this, files, folder] {
        QStringList paths;
        bool good = true;
        for (const QUrl &u : files) {
            const QString name = QFileInfo(u.toString()).fileName().section('/', -1);
            const QString to = folder.filePath(QUuid::createUuid().toString(QUuid::Id128));
            QFile in(u.toString()), out(to + "/" + (name.isEmpty() || name.startsWith('.') ? QString("file") : name));
            bool done = QDir().mkpath(to) && in.open(QIODevice::ReadOnly) && in.size() <= (100 << 20) && out.open(QIODevice::WriteOnly);
            qint64 n = 0;
            while (done && !in.atEnd()) {
                const QByteArray b = in.read(1 << 20);
                n += b.size();
                done = !b.isEmpty() && n <= (100 << 20) && out.write(b) == b.size();
            }
            if (done)
                paths << out.fileName();
            good = good && done;
        }
        QMetaObject::invokeMethod(this, [this, paths, good] {
            if (!good)
                emit said(tr("Some files could not be read, or are larger than 100 MB."));
            if (m_chosen.isCallable())
                giveChosen(paths);
            m_chosen = QJSValue();
        });
    });
    connect(t, &QThread::finished, t, &QObject::deleteLater);
    t->start();
}
void Core::chooseFiles(const QJSValue &done) {
    m_chosen = done;
    emit wantsFiles();
}
#else
void Core::chosen(const QList<QUrl> &files) {
    QStringList paths;
    for (const QUrl &u : files)
        if (u.isLocalFile())
            paths << u.toLocalFile();
    if (m_chosen.isCallable() && !paths.isEmpty())
        giveChosen(paths);
    m_chosen = QJSValue();
}
void Core::chooseFiles(const QJSValue &done) {
    m_chosen = done;
    auto *d = new QFileDialog(nullptr, tr("Add files"));
    d->setAttribute(Qt::WA_DeleteOnClose);
    d->setFileMode(QFileDialog::ExistingFiles);
    // Qt's own dialog has no urlsSelected, unlike those of the desktops.
    connect(d, &QDialog::accepted, this, [this, d] { chosen(d->selectedUrls()); });
    d->open();
}
#endif

void Core::setProblem(const QString &error) {
    m_locked = error.startsWith("locked:");
    m_problem = coreText(m_locked ? error.mid(7) : error);
    emit problemChanged();
}

void Core::setBusy(bool busy) {
    m_busy = busy;
    emit busyChanged();
}

void Core::unlock(const QString &code) {
    setBusy(true);
    sg_unlock(code.toUtf8().data());
}

void Core::startOver() {
    setBusy(true);
    sg_start_over();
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
    if (event == "picture") {
        emit picture();
        return;
    }
    if (event == "notify") {
        emit note(o["from"].toString(), o["title"].toString(), o["text"].toString());
        return;
    }
    if (event == "clipboard") {
        if (const auto p = QByteArray::fromBase64(o["picture"].toString().toLatin1()); !p.isEmpty())
            QGuiApplication::clipboard()->setImage(QImage::fromData(p, "PNG"));
        else
            QGuiApplication::clipboard()->setText(o["text"].toString());
        return;
    }
    if (event == "busy") {
        setBusy(true);
        return;
    }
    if (event == "started" || event == "failed") {
        setProblem(o["error"].toString());
        setBusy(false);
        m_asked = false; // the answer may have been lost
        refresh();
        emit changed();
        return;
    }
    if (event == "show") {
        emit show();
        if (const QString n = o["number"].toString(); !n.isEmpty())
            emit dial(n);
        return;
    }
    if (event == "stopped") {
        if (const QString log = o["log"].toString(); log.isEmpty())
            setProblem(tr("It has stopped because of a problem. \"kothawoc log\" shows details."));
        else
            setProblem(tr("It has stopped because of a problem. Details are in the file %1.").arg(log));
        return;
    }
    const int id = o["call"].toInt();
    const QString error = coreText(o["error"].toString());
    if (id == 0) { // the answer to refresh
        m_asked = false;
        if (error.isEmpty()) {
            m_state = coreProblems(o["result"]).toObject().toVariantMap();
            emit stateChanged();
        }
        if (m_again)
            refresh();
        return;
    }
    if (m_sending.remove(id)) {
        m_waiting.remove(id);
        emit said(error.isEmpty() ? tr("Sent") : error);
        return;
    }
    QJSValue done = m_waiting.take(id);
    if (!done.isCallable())
        return;
    QJSEngine *engine = qjsEngine(this);
    if (!engine)
        return;
    const QJSValue r = done.call({engine->toScriptValue(coreProblems(o["result"]).toVariant()), QJSValue(error)});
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

void Core::input(const QString &device, const QVariantMap &event) { sg_input(device.toUtf8().data(), encode(event).data()); }

void Core::copy(const QString &text) { QGuiApplication::clipboard()->setText(text); }
bool Core::openLink(const QString &address) {
    const QUrl url(address, QUrl::StrictMode);
    // Nothing else may be started by what others write.
    if (!url.isValid() || !QStringList{"http", "https", "mailto"}.contains(url.scheme().toLower()))
        return false;
    return QDesktopServices::openUrl(url);
}
QString Core::pasted() const { return QGuiApplication::clipboard()->text(); }

QString Core::pastedPicture() const {
    const QMimeData *data = QGuiApplication::clipboard()->mimeData();
    if (!data || !data->hasImage() || data->hasText() || data->data("x-kde-passwordManagerHint") == "secret")
        return {};
    QByteArray file;
    QBuffer b(&file);
    b.open(QIODevice::WriteOnly);
    qvariant_cast<QImage>(data->imageData()).save(&b, "PNG");
    return QString::fromLatin1(file.toBase64());
}

#ifdef Q_OS_ANDROID
static const char *activity = "io/github/kothawoc/app/MainActivity";
void Core::openFolder(const QString &) {
    QJniObject::callStaticMethod<void>(activity, "openFiles", QNativeInterface::QAndroidApplication::context());
}
void Core::openFiles(const QString &) {}
bool Core::mayStayAwake() const {
    return QJniObject::callStaticMethod<jboolean>(activity, "mayStayAwake", QNativeInterface::QAndroidApplication::context());
}
void Core::askToStayAwake() {
    QJniObject::callStaticMethod<void>(activity, "askToStayAwake", QNativeInterface::QAndroidApplication::context());
}
void Core::switchOff() {
    QJniObject::callStaticMethod<void>(activity, "switchOff", QNativeInterface::QAndroidApplication::context());
}
void Core::giveSound(const QString &device, const QJSValue &) {
    QJniObject::callStaticMethod<void>(activity, "giveSound", QNativeInterface::QAndroidApplication::context(), QJniObject::fromString(device).object<jstring>());
}

void Core::sendPasted(const QString &device) {
    QJniObject::callStaticMethod<void>(activity, "sendPasted", QNativeInterface::QAndroidApplication::context(), QJniObject::fromString(device).object<jstring>());
}

void Core::allowSound(const QString &device, const QJSValue &) {
    QJniObject::callStaticMethod<void>(activity, "allowSound", QNativeInterface::QAndroidApplication::context(), QJniObject::fromString(device).object<jstring>());
}

void Core::askForNotes() {
    QJniObject::callStaticMethod<void>(activity, "askForNotes", QNativeInterface::QAndroidApplication::context());
}

void Core::askForCalls() {
    QJniObject::callStaticMethod<void>(activity, "askForCalls", QNativeInterface::QAndroidApplication::context());
}

void Core::askForTexts() {
    QJniObject::callStaticMethod<void>(activity, "askForTexts", QNativeInterface::QAndroidApplication::context());
}

bool Core::mayUseHands() const {
    return QJniObject::callStaticMethod<jboolean>(activity, "mayUseHands", QNativeInterface::QAndroidApplication::context());
}
void Core::askForHands() {
    QJniObject::callStaticMethod<void>(activity, "askForHands", QNativeInterface::QAndroidApplication::context());
}
void Core::openAppInfo() {
    QJniObject::callStaticMethod<void>(activity, "openAppInfo", QNativeInterface::QAndroidApplication::context());
}

void Core::stayLit(bool yes) {
    QJniObject::callStaticMethod<void>(activity, "stayLit", QNativeInterface::QAndroidApplication::context(), jboolean(yes));
}

void Core::askForPhone() {
    QJniObject::callStaticMethod<void>(activity, "askForPhone", QNativeInterface::QAndroidApplication::context());
}
void Core::pickFiles(const QString &device) {
    QJniObject::callStaticMethod<void>(activity, "pickFiles", "(Landroid/content/Context;Ljava/lang/String;)V",
        QNativeInterface::QAndroidApplication::context().object(), QJniObject::fromString(device).object<jstring>());
}
#else
void Core::pickFiles(const QString &device) {
    auto *d = new QFileDialog(nullptr, tr("Send files"));
    d->setAttribute(Qt::WA_DeleteOnClose);
    d->setFileMode(QFileDialog::ExistingFiles);
    connect(d, &QDialog::accepted, this, [this, d, device] { sendFiles(device, d->selectedUrls()); });
    d->open();
}
void Core::openFolder(const QString &path) { QDesktopServices::openUrl(QUrl::fromLocalFile(path)); }
void Core::openFiles(const QString &address) {
    // Each desktop has its own name for it.
    const bool kde = qEnvironmentVariable("XDG_CURRENT_DESKTOP").contains("KDE", Qt::CaseInsensitive);
    QDesktopServices::openUrl(QUrl((kde ? "webdav://" : "dav://") + address));
}
bool Core::mayStayAwake() const { return true; }
void Core::askToStayAwake() {}
void Core::switchOff() { QCoreApplication::quit(); }
void Core::askForPhone() {}
void Core::askForCalls() {}
void Core::askForTexts() {}
bool Core::mayUseHands() const { return true; }
void Core::askForHands() {}
void Core::openAppInfo() {}
void Core::stayLit(bool) {}
void Core::askForNotes() {}
void Core::sendPasted(const QString &) {}
void Core::giveSound(const QString &device, const QJSValue &done) { call("sound", {{"id", device}, {"action", "give"}}, done); }
void Core::allowSound(const QString &device, const QJSValue &done) { call("screen.answer", {{"id", device}, {"kind", "sound"}, {"yes", true}}, done); }
#endif

void Core::giveCamera(const QString &device, const QJSValue &done) {
#if QT_CONFIG(permissions)
    // Android asks the user once. It allows the camera only while the window is in front.
    const bool refused = qApp->checkPermission(QCameraPermission{}) == Qt::PermissionStatus::Denied;
    qApp->requestPermission(QCameraPermission{}, this, [=, this](const QPermission &p) {
        if (p.status() == Qt::PermissionStatus::Granted)
            call("camera", {{"id", device}, {"action", "give"}}, done);
        else if (refused)
            openAppInfo(); // it may not ask again
    });
#else
    call("camera", {{"id", device}, {"action", "give"}}, done);
#endif
}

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
    return QStandardPaths::writableLocation(QStandardPaths::GenericConfigLocation) + "/autostart/kothawoc.desktop";
}

bool Core::autostart() const { return QFile::exists(autostartFile()); }

void Core::setAutostart(bool on) {
    if (on) {
        QDir().mkpath(QFileInfo(autostartFile()).path());
        QFile f(autostartFile());
        QString path = qEnvironmentVariable("APPIMAGE", QCoreApplication::applicationFilePath());
        path.replace('\\', "\\\\\\\\").replace('"', "\\\\\"").replace('`', "\\\\`").replace('$', "\\\\$").replace('%', "%%");
        if (f.open(QIODevice::WriteOnly | QIODevice::Truncate))
            f.write("[Desktop Entry]\nType=Application\nName=Kothawoc\nExec=\"" + path.toUtf8() + "\" --hidden\n"
                    "X-KDE-autostart-after=panel\nX-GNOME-Autostart-Delay=5\n"); // the tray must be there
    } else {
        QFile::remove(autostartFile());
    }
    emit autostartChanged();
}
