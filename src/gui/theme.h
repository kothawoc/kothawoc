#pragma once
#include <QObject>
#include <QPointer>

// Theme is whether the window is light or dark: as the system, or as chosen.
class Theme : public QObject {
    Q_OBJECT
    Q_PROPERTY(QString mode READ mode WRITE setMode NOTIFY changed) // "system", "light" or "dark"
    Q_PROPERTY(bool dark READ dark NOTIFY changed)

public:
    explicit Theme(QObject *parent = nullptr);
    QString mode() const { return m_mode; }
    void setMode(const QString &mode);
    bool dark() const;
    // paint is for styles that bring colours of their own.
    void paint(QObject *window);

signals:
    void changed();

protected:
    bool eventFilter(QObject *o, QEvent *e) override;

private:
    void apply();
    void paintWindow();
    QString m_mode;
    QPointer<QObject> m_window;
    bool m_own = false, m_applying = false, m_painted = false;
};
