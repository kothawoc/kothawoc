#pragma once
#include <QObject>
#include <QTranslator>
#include <QVariantList>

// Language is that of the window: as the system, or as chosen.
class Language : public QObject {
    Q_OBJECT
    Q_PROPERTY(QString chosen READ chosen WRITE setChosen NOTIFY changed) // empty for the system's
    Q_PROPERTY(QVariantList all READ all CONSTANT) // that there are, each with its value and text
    Q_PROPERTY(bool mirrored READ mirrored NOTIFY changed) // is written from right to left

public:
    explicit Language(QObject *parent = nullptr);
    QString chosen() const { return m_chosen; }
    void setChosen(const QString &code);
    QVariantList all() const;
    bool mirrored() const;

signals:
    void changed();

private:
    void apply();
    QString m_chosen;
    QTranslator m_own, m_qt;
};
