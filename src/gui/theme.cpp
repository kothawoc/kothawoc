#include "theme.h"

#include <QEvent>
#include <QFile>
#include <QGuiApplication>
#include <QMetaEnum>
#include <QMetaProperty>
#include <QPalette>
#include <QQuickStyle>
#include <QSettings>
#include <QStandardPaths>
#include <QStyleHints>
#include <QTimer>

static bool isDark(const QPalette &p) { return p.color(QPalette::Window).lightness() < p.color(QPalette::WindowText).lightness(); }

#ifndef Q_OS_ANDROID
// fromFile reads the colours of a scheme of KDE. Its programs, and the style for
// Qt Quick that is used there, go by these files.
static bool fromFile(const QString &name, QPalette *p) {
    if (name.isEmpty())
        return false;
    QSettings s(name, QSettings::IniFormat);
    auto color = [&s](const char *group, const char *key) {
        const QStringList l = s.value(QString("Colors:%1/%2").arg(group, key)).toStringList();
        return l.size() < 3 ? QColor() : QColor(l[0].toInt(), l[1].toInt(), l[2].toInt());
    };
    const struct {
        QPalette::ColorRole role;
        const char *group, *key;
    } roles[] = {
        {QPalette::Window, "Window", "BackgroundNormal"}, {QPalette::WindowText, "Window", "ForegroundNormal"},
        {QPalette::Base, "View", "BackgroundNormal"}, {QPalette::AlternateBase, "View", "BackgroundAlternate"},
        {QPalette::Text, "View", "ForegroundNormal"}, {QPalette::PlaceholderText, "View", "ForegroundInactive"},
        {QPalette::Button, "Button", "BackgroundNormal"}, {QPalette::ButtonText, "Button", "ForegroundNormal"},
        {QPalette::Highlight, "Selection", "BackgroundNormal"}, {QPalette::HighlightedText, "Selection", "ForegroundNormal"},
        {QPalette::ToolTipBase, "Tooltip", "BackgroundNormal"}, {QPalette::ToolTipText, "Tooltip", "ForegroundNormal"},
        {QPalette::Link, "View", "ForegroundLink"}, {QPalette::LinkVisited, "View", "ForegroundVisited"},
    };
    const QColor button = color("Button", "BackgroundNormal"), window = color("Window", "BackgroundNormal");
    if (!button.isValid() || !window.isValid())
        return false;
    *p = QPalette(button, window); // and the shades for edges
    for (const auto &r : roles)
        if (const QColor c = color(r.group, r.key); c.isValid())
            p->setColor(r.role, c);
    return true;
}

static QPalette builtIn(bool dark) {
    QPalette p(dark ? QColor(49, 54, 59) : QColor(239, 239, 239), dark ? QColor(32, 35, 38) : QColor(239, 239, 239));
    const QColor text = dark ? QColor(252, 252, 252) : QColor(0, 0, 0);
    for (const auto r : {QPalette::WindowText, QPalette::Text, QPalette::ButtonText, QPalette::ToolTipText})
        p.setColor(r, text);
    p.setColor(QPalette::Base, dark ? QColor(20, 22, 24) : QColor(255, 255, 255));
    p.setColor(QPalette::AlternateBase, dark ? QColor(29, 31, 34) : QColor(247, 247, 247));
    p.setColor(QPalette::ToolTipBase, dark ? QColor(49, 54, 59) : QColor(255, 255, 220));
    p.setColor(QPalette::PlaceholderText, QColor(text.red(), text.green(), text.blue(), 128));
    p.setColor(QPalette::Highlight, QColor(48, 140, 198));
    p.setColor(QPalette::HighlightedText, QColor(255, 255, 255));
    p.setColor(QPalette::Link, dark ? QColor(29, 153, 243) : QColor(0, 0, 255));
    return p;
}

static void fade(QPalette *p) {
    for (const auto r : {QPalette::WindowText, QPalette::Text, QPalette::ButtonText}) {
        const QColor a = p->color(QPalette::Active, r), b = p->color(QPalette::Active, QPalette::Window);
        p->setColor(QPalette::Disabled, r, QColor((a.red() + b.red()) / 2, (a.green() + b.green()) / 2, (a.blue() + b.blue()) / 2));
    }
}
#endif

Theme::Theme(QObject *parent) : QObject(parent) {
    m_mode = QSettings("personalsync", "window").value("theme", "system").toString();
    apply();
    connect(qGuiApp->styleHints(), &QStyleHints::colorSchemeChanged, this, [this] { apply(); });
    qGuiApp->installEventFilter(this);
}

void Theme::setMode(const QString &mode) {
    if (mode == m_mode || (mode != "system" && mode != "light" && mode != "dark"))
        return;
    m_mode = mode;
    QSettings("personalsync", "window").setValue("theme", mode);
    apply();
}

bool Theme::dark() const {
#ifdef Q_OS_ANDROID
    if (m_mode == "light" || m_mode == "dark")
        return m_mode == "dark";
    return qGuiApp->styleHints()->colorScheme() == Qt::ColorScheme::Dark;
#else
    return isDark(qGuiApp->palette());
#endif
}

bool Theme::eventFilter(QObject *o, QEvent *e) {
    // The system changed its colours, also where it does not say more.
    if (o == qGuiApp && e->type() == QEvent::ApplicationPaletteChange && !m_applying)
        QTimer::singleShot(0, this, [this] { apply(); });
    return QObject::eventFilter(o, e);
}

void Theme::paint(QObject *window) {
    m_window = window;
    paintWindow();
}

void Theme::paintWindow() {
#ifndef Q_OS_ANDROID
    if (!m_window || QQuickStyle::name() == "org.kde.desktop") // that one reads the file
        return;
    QObject *all = m_window->property("palette").value<QObject *>();
    if (!all)
        return;
    const QPalette p = qGuiApp->palette();
    const QMetaEnum roles = QMetaEnum::fromType<QPalette::ColorRole>();
    QObject *off = all->property("disabled").value<QObject *>();
    const bool chosen = m_mode == "light" || m_mode == "dark"; // some styles look only once, when they start
    for (int i = 0; i < roles.keyCount(); i++) {
        QByteArray name(roles.key(i));
        name[0] = char(QChar::toLower(uint(name[0])));
        for (QObject *o : {all, off}) {
            const int at = o ? o->metaObject()->indexOfProperty(name) : -1;
            if (at < 0)
                continue;
            const QMetaProperty m = o->metaObject()->property(at);
            if (chosen)
                m.write(o, p.color(o == off ? QPalette::Disabled : QPalette::Active, QPalette::ColorRole(roles.value(i))));
            else if (m_painted)
                m.reset(o);
        }
    }
    m_painted = chosen;
#endif
}

void Theme::apply() {
    if (m_applying)
        return;
    m_applying = true;
    const bool system = m_mode != "light" && m_mode != "dark", want = m_mode == "dark";
    qGuiApp->styleHints()->setColorScheme(system ? Qt::ColorScheme::Unknown : want ? Qt::ColorScheme::Dark : Qt::ColorScheme::Light);
#ifndef Q_OS_ANDROID
    // Not every desktop listens to that.
    static const char path[] = "KDE_COLOR_SCHEME_PATH";
    if (m_own && (system || isDark(qGuiApp->palette()) != want)) {
        qGuiApp->setProperty(path, QVariant());
        qGuiApp->setPalette(QPalette());
        m_own = false;
    }
    if (!system && isDark(qGuiApp->palette()) != want) {
        const QString file = QStandardPaths::locate(QStandardPaths::GenericDataLocation, want ? "color-schemes/BreezeDark.colors" : "color-schemes/BreezeLight.colors");
        QPalette p;
        if (fromFile(file, &p))
            qGuiApp->setProperty(path, file);
        else
            p = builtIn(want);
        fade(&p);
        qGuiApp->setPalette(p);
        m_own = true;
    }
#endif
    m_applying = false;
    paintWindow();
    emit changed();
}
