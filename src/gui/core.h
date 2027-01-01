// The Go core, for QML.
#pragma once

#include <QJsonArray>
#include <QJSValue>
#include <QObject>
#include <QUrl>
#include <QVariantMap>
#include <QtQml/qqmlregistration.h>

class Core : public QObject {
    Q_OBJECT
    QML_ANONYMOUS
    // What app.State has. Empty until it runs.
    Q_PROPERTY(QVariantMap state READ state NOTIFY stateChanged)
    Q_PROPERTY(QString problem READ problem NOTIFY problemChanged)
    // Whether the problem can be solved with a recovery code.
    Q_PROPERTY(bool locked READ locked NOTIFY problemChanged)
    // While it converts files, for example.
    Q_PROPERTY(bool busy READ busy NOTIFY busyChanged)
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
    bool locked() const { return m_locked; }
    bool busy() const { return m_busy; }
    bool scanner() const;
    bool desktop() const;
    bool autostart() const;
    void setAutostart(bool on);

    // Asks for something. done(result, error) is called with the answer.
    Q_INVOKABLE void call(const QString &what, const QVariantMap &arguments = {}, const QJSValue &done = {});
    Q_INVOKABLE void copy(const QString &text);
    // Opens a page or a mail address from a post in the usual program.
    Q_INVOKABLE bool openLink(const QString &address);
    Q_INVOKABLE QString pasted() const;
    Q_INVOKABLE QString pastedPicture() const; // a PNG file in base64, if there is one and no text
    Q_INVOKABLE void sendPasted(const QString &device); // on Android, what is not text
    // Tries again to start. The code may be empty.
    Q_INVOKABLE void unlock(const QString &code);
    // Begins with a new identity if this one is locked for good.
    Q_INVOKABLE void startOver();
    Q_INVOKABLE void openFolder(const QString &path);
    Q_INVOKABLE QStringList licences() const; // names of the parts by others
    Q_INVOKABLE QStringList licence(const QString &name) const; // its lines
    // Opens an address in the file manager.
    Q_INVOKABLE void openFiles(const QString &address);
    // Whether Android lets it work while the phone sleeps.
    Q_INVOKABLE bool mayStayAwake() const;
    Q_INVOKABLE void askToStayAwake();
    Q_INVOKABLE void giveCamera(const QString &device, const QJSValue &done = {}); // of a phone, which may have to allow it
    Q_INVOKABLE void switchOff(); // until the app is opened again
    // Asks Android for its calendar and contacts, if that is needed.
    Q_INVOKABLE void askForPhone();
    // And to see and make calls.
    Q_INVOKABLE void askForCalls();
    Q_INVOKABLE void askForTexts(); // to read them
    Q_INVOKABLE bool mayUseHands() const;
    Q_INVOKABLE void askForHands();
    Q_INVOKABLE void openAppInfo();
    Q_INVOKABLE void stayLit(bool yes); // the display of a phone
    // And to see the notifications of other apps.
    Q_INVOKABLE void askForNotes();
    // Gives the sound of this device to another, on Android after its questions.
    Q_INVOKABLE void giveSound(const QString &device, const QJSValue &done);
    // Lets one that sees the screen hear it too, the same way.
    Q_INVOKABLE void allowSound(const QString &device, const QJSValue &done);
    // Moves the pointer or types on a device that is being controlled.
    Q_INVOKABLE void input(const QString &device, const QVariantMap &event);
    // Lets the user choose files for a device.
    Q_INVOKABLE void pickFiles(const QString &device);
    // Lets the user choose files to go with a post. done gets their path, name and size.
    Q_INVOKABLE void chooseFiles(const QJSValue &done);
    Q_INVOKABLE void chosen(const QList<QUrl> &files);
    Q_INVOKABLE QJsonArray filesOf(const QList<QUrl> &files); // what was dropped, for Chosen
    Q_INVOKABLE QUrl fileUrl(const QString &path) const { return QUrl::fromLocalFile(path); }
    Q_INVOKABLE void sendFiles(const QString &device, const QList<QUrl> &files);

signals:
    void stateChanged();
    void problemChanged();
    void busyChanged();
    void autostartChanged();
    void changed(); // something in the files or links
    void show();
    void dial(const QString &number); // the user may want to call that
    void picture(); // there is a new one of another device's screen
    void said(const QString &text); // for the user
    void wantsFiles(); // the window opens Android's choice
    void note(const QString &from, const QString &title, const QString &text);

private:
    QJSValue m_chosen;
    QJsonArray described(const QStringList &paths) const;
    void giveChosen(const QStringList &paths);
    static void receive(void *self, const char *json);
    void handle(const QByteArray &json);
    void refresh();
    void watchClipboard();
    void watchScreens();
    void setProblem(const QString &error);
    void setBusy(bool busy);

    QVariantMap m_state;
    QString m_problem;
    QHash<int, QJSValue> m_waiting;
    QSet<int> m_sending; // files
    int m_next = 1;
    bool m_started = false, m_locked = false, m_busy = false;
    bool m_asked = false, m_again = false;
};
