#include "language.h"

#include <QDir>
#include <QGuiApplication>
#include <QLibraryInfo>
#include <QLocale>
#include <QRegularExpression>
#include <QSettings>

#ifdef Q_OS_ANDROID
#include <QJniObject>
#else
#include "libpersonalsync.h"
#endif

static QString file(const QString &code) { return ":/i18n/personalsync_" + code + ".qm"; }
static bool there(const QString &code) { return code == "en" || QFile::exists(file(code)); }

// system gives the languages of the user, and the way dates and the like are written.
static QStringList system(QLocale *locale) {
#ifdef Q_OS_ANDROID
    // What Qt knows is the language that was chosen for this app.
    const QStringList l = QJniObject::callStaticMethod<jstring>("personalsync/app/MainActivity", "systemLanguages", QNativeInterface::QAndroidApplication::context()).toString().split(',', Qt::SkipEmptyParts);
    *locale = l.isEmpty() ? QLocale::c() : QLocale(l.first());
    return l;
#else
    static const QLocale at = QLocale::system();
    *locale = at;
    return at.uiLanguages();
#endif
}

Language::Language(QObject *parent) : QObject(parent) {
    m_chosen = QSettings("personalsync", "window").value("language").toString();
    if (!there(m_chosen))
        m_chosen.clear();
    apply();
}

void Language::setChosen(const QString &code) {
    if (code == m_chosen || (!code.isEmpty() && !there(code)))
        return;
    m_chosen = code;
    QSettings("personalsync", "window").setValue("language", code);
    apply();
#ifdef Q_OS_ANDROID
    // For notifications, and what other apps show of this one.
    QJniObject::callStaticMethod<void>("personalsync/app/MainActivity", "setLanguage", QNativeInterface::QAndroidApplication::context(), QJniObject::fromString(code).object<jstring>());
#endif
    emit changed();
}

QVariantList Language::all() const {
    // Each in its own language, for those who cannot read the one that is set.
    static const QMap<QString, QString> names = {
        {"ar", "العربية"}, {"de", "Deutsch"}, {"en", "English"}, {"es", "Español"}, {"fr", "Français"},
        {"it", "Italiano"}, {"nl", "Nederlands"}, {"ru", "Русский"}, {"zh", "简体中文"}};
    QStringList codes{"en"};
    for (const QString &f : QDir(":/i18n").entryList({"personalsync_*.qm"}))
        codes << f.section('_', 1).section('.', 0, 0);
    codes.sort();
    QVariantList out;
    for (const QString &c : codes)
        out << QVariantMap{{"value", c}, {"text", names.value(c, QLocale(c).nativeLanguageName())}};
    return out;
}

bool Language::mirrored() const { return qGuiApp->layoutDirection() == Qt::RightToLeft; }

void Language::apply() {
    qGuiApp->removeTranslator(&m_own);
    qGuiApp->removeTranslator(&m_qt);
    // The first one of the user that there is. The texts themselves are English.
    QString code = m_chosen;
    QLocale sys;
    for (const QString &l : system(&sys)) {
        if (!code.isEmpty())
            break;
        if (const QString c = l.section(QRegularExpression("[-_]"), 0, 0); there(c))
            code = c;
    }
    if (code.isEmpty())
        code = "en";
    // Dates and the like are as the system has them, unless that is another language.
    const QLocale own(code);
    QLocale::setDefault(m_chosen.isEmpty() || own.language() == sys.language() ? sys : own);
    if (code != "en") {
        for (const QString &name : {"qtbase_" + code, "qtbase_" + own.name()}) // its dialogs and menus
            if (m_qt.load(name, QLibraryInfo::path(QLibraryInfo::TranslationsPath))) {
                qGuiApp->installTranslator(&m_qt);
                break;
            }
        if (m_own.load(file(code)))
            qGuiApp->installTranslator(&m_own);
    }
#ifndef Q_OS_ANDROID // where the core is in another process, and SyncService says it
    sg_language(code.toUtf8().data());
#endif
    qGuiApp->setLayoutDirection(own.textDirection());
}
