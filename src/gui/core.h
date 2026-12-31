// The Go core, for QML.
#pragma once

#include <QJSValue>
#include <QObject>
#include <QVariantMap>
#include <QtQml/qqmlregistration.h>

class Core : public QObject {
    Q_OBJECT
    QML_ANONYMOUS
    // What app.State has. Empty until it runs.
    Q_PROPERTY(QVariantMap state READ state NOTIFY stateChanged)
    Q_PROPERTY(QString problem READ problem NOTIFY problemChanged)
    Q_PROPERTY(bool scanner READ scanner CONSTANT)
    Q_PROPERTY(bool desktop READ desktop CONSTANT)
    Q_PROPERTY(bool autostart READ autostart WRITE setAutostart NOTIFY autostartChanged)

public:
    using QObject::QObject;
    ~Core() override;

    // Returns false if the program was running already, and shows itself now.
    bool start(const QVariantMap &options);

    QVariantMap state() const { return m_state; }
    QString problem() const { return m_problem; }
    bool scanner() const;
    bool desktop() const;
    bool autostart() const;
    void setAutostart(bool on);

    // Asks for something. done(result, error) is called with the answer.
    Q_INVOKABLE void call(const QString &what, const QVariantMap &arguments = {}, const QJSValue &done = {});
    Q_INVOKABLE void copy(const QString &text);
    Q_INVOKABLE QString pasted() const;
    Q_INVOKABLE void openFolder(const QString &path);
    // Whether Android lets it work while the phone sleeps.
    Q_INVOKABLE bool mayStayAwake() const;
    Q_INVOKABLE void askToStayAwake();

signals:
    void stateChanged();
    void problemChanged();
    void autostartChanged();
    void changed(); // something in the files or links
    void show();
    void note(const QString &from, const QString &title, const QString &text);

private:
    static void receive(void *self, const char *json);
    void handle(const QByteArray &json);
    void refresh();

    QVariantMap m_state;
    QString m_problem;
    QHash<int, QJSValue> m_waiting;
    int m_next = 1;
    bool m_running = false;
    bool m_asked = false, m_again = false;
};
