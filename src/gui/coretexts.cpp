#include "coretexts.h"

#include <QCoreApplication>
#include <QJsonArray>
#include <QJsonObject>
#include <QList>
#include <QRegularExpression>
#include <QStringList>

// The English texts, with %1 and %2 in this order for what the core puts in.
// What follows ": " at the end may be another error, and is translated too.
// src/app/coretexts_test.go checks that the core still has them all. It reads this
// file, so there is one text in each line.
static const char *const errors[] = {
    // Anything
    QT_TRANSLATE_NOOP("CoreTexts", "%1 is not connected"),
    QT_TRANSLATE_NOOP("CoreTexts", "not connected"),
    QT_TRANSLATE_NOOP("CoreTexts", "no answer"),
    QT_TRANSLATE_NOOP("CoreTexts", "not understood"),
    QT_TRANSLATE_NOOP("CoreTexts", "not allowed"),
    QT_TRANSLATE_NOOP("CoreTexts", "timed out"),
    QT_TRANSLATE_NOOP("CoreTexts", "too long"),
    QT_TRANSLATE_NOOP("CoreTexts", "too large"),
    QT_TRANSLATE_NOOP("CoreTexts", "too many"),
    QT_TRANSLATE_NOOP("CoreTexts", "that is too long"),
    QT_TRANSLATE_NOOP("CoreTexts", "there is no text"),
    QT_TRANSLATE_NOOP("CoreTexts", "empty name"),
    QT_TRANSLATE_NOOP("CoreTexts", "unusable name"),
    QT_TRANSLATE_NOOP("CoreTexts", "it needs a name"),
    QT_TRANSLATE_NOOP("CoreTexts", "not ready yet, try again"),
    QT_TRANSLATE_NOOP("CoreTexts", "refused by the other device"),
    QT_TRANSLATE_NOOP("CoreTexts", "refused by the other device: %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "not enough space on this device"),
    QT_TRANSLATE_NOOP("CoreTexts", "the message is too large"),
    QT_TRANSLATE_NOOP("CoreTexts", "the connection was lost"),
    QT_TRANSLATE_NOOP("CoreTexts", "that is not one of your devices"),
    QT_TRANSLATE_NOOP("CoreTexts", "it has to be allowed there first, in what it shows about this device"),
    QT_TRANSLATE_NOOP("CoreTexts", "it has to be allowed on the phone first, in what it shows about this device"),
    // Starting, and protection
    QT_TRANSLATE_NOOP("CoreTexts", "locked: the system's key store is needed, or the recovery code"),
    QT_TRANSLATE_NOOP("CoreTexts", "locked: the system's key store is needed, or the recovery code (%1)"),
    QT_TRANSLATE_NOOP("CoreTexts", "that is not the recovery code of this profile"),
    QT_TRANSLATE_NOOP("CoreTexts", "this profile is in use: %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "make a recovery code first. Without it, everything is lost if the key store is"),
    QT_TRANSLATE_NOOP("CoreTexts", "not enough space: %1 MB are needed for a while, and %2 MB are free"),
    QT_TRANSLATE_NOOP("CoreTexts", "it is busy with the last change"),
    QT_TRANSLATE_NOOP("CoreTexts", "this system has no key store that can be used"),
    QT_TRANSLATE_NOOP("CoreTexts", "the files are encrypted; switch that off first"),
    QT_TRANSLATE_NOOP("CoreTexts", "the system's key store did not answer. Is it waiting for a password?"),
    QT_TRANSLATE_NOOP("CoreTexts", "the system's key store: %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "synced folder is missing or was replaced; if you removed it on purpose, also remove the profile's sync folder"),
    // Linking devices and people
    QT_TRANSLATE_NOOP("CoreTexts", "Connecting"),
    QT_TRANSLATE_NOOP("CoreTexts", "Connecting through Tor. This often takes a minute"),
    QT_TRANSLATE_NOOP("CoreTexts", "Waiting for Tor to start (%1%)"),
    QT_TRANSLATE_NOOP("CoreTexts", "Waiting for the answer on %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "The code was not used in time."),
    QT_TRANSLATE_NOOP("CoreTexts", "there is no question to answer"),
    QT_TRANSLATE_NOOP("CoreTexts", "this is not a pairing code"),
    QT_TRANSLATE_NOOP("CoreTexts", "this pairing code is for a newer version"),
    QT_TRANSLATE_NOOP("CoreTexts", "the pairing code is damaged or not complete"),
    QT_TRANSLATE_NOOP("CoreTexts", "the pairing code is wrong or was used before"),
    QT_TRANSLATE_NOOP("CoreTexts", "not connected: it was declined"),
    QT_TRANSLATE_NOOP("CoreTexts", "the other device stopped: %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "this code is of another person. Read it under People"),
    QT_TRANSLATE_NOOP("CoreTexts", "this code is for adding a device of one's own. Your friend has to show the one under People"),
    QT_TRANSLATE_NOOP("CoreTexts", "this is the code of this device; read it with the other one"),
    QT_TRANSLATE_NOOP("CoreTexts", "there is no way to reach the other device while Tor is off"),
    QT_TRANSLATE_NOOP("CoreTexts", "the other device is not showing this code any longer; make a new one"),
    QT_TRANSLATE_NOOP("CoreTexts", "cannot reach the other device"),
    QT_TRANSLATE_NOOP("CoreTexts", "it took too long. Is the other device still showing its code? (%1)"),
    QT_TRANSLATE_NOOP("CoreTexts", "this device may not add or remove your devices; do it on one that may"),
    QT_TRANSLATE_NOOP("CoreTexts", "no other device could add or remove devices then; choose another one first"),
    QT_TRANSLATE_NOOP("CoreTexts", "make your own card first, under People"),
    QT_TRANSLATE_NOOP("CoreTexts", "you have no card yet"),
    QT_TRANSLATE_NOOP("CoreTexts", "you already have a card"),
    QT_TRANSLATE_NOOP("CoreTexts", "that is the key of somebody else, or of another card of yours"),
    QT_TRANSLATE_NOOP("CoreTexts", "that device already belongs to %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "that is your own card"),
    QT_TRANSLATE_NOOP("CoreTexts", "that is you"),
    QT_TRANSLATE_NOOP("CoreTexts", "you are connected already"),
    QT_TRANSLATE_NOOP("CoreTexts", "that is too large for a card"),
    QT_TRANSLATE_NOOP("CoreTexts", "your card is too large to be sent this way"),
    QT_TRANSLATE_NOOP("CoreTexts", "the card cannot be read"),
    QT_TRANSLATE_NOOP("CoreTexts", "the other person sent no card"),
    QT_TRANSLATE_NOOP("CoreTexts", "the other device is not of the person on the card"),
    QT_TRANSLATE_NOOP("CoreTexts", "that person is not in the address book"),
    QT_TRANSLATE_NOOP("CoreTexts", "that person is not known from mail"),
    QT_TRANSLATE_NOOP("CoreTexts", "a contact with that address is somebody else"),
    QT_TRANSLATE_NOOP("CoreTexts", "do that on a device that has it already"),
    QT_TRANSLATE_NOOP("CoreTexts", "that device has not been confirmed as yours"),
    QT_TRANSLATE_NOOP("CoreTexts", "too many requests are waiting"),
    QT_TRANSLATE_NOOP("CoreTexts", "that request is gone"),
    // Mail accounts
    QT_TRANSLATE_NOOP("CoreTexts", "fetching: %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "sending: %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "login refused"),
    QT_TRANSLATE_NOOP("CoreTexts", "login refused: %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "the server closed the connection"),
    QT_TRANSLATE_NOOP("CoreTexts", "the server cannot tell messages apart (UIDL): %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "this account is only used through Tor, which is not connected"),
    QT_TRANSLATE_NOOP("CoreTexts", "Tor cannot reach a server on this device"),
    QT_TRANSLATE_NOOP("CoreTexts", "account name \"%1\": use up to 40 lower-case letters, digits, - and _"),
    QT_TRANSLATE_NOOP("CoreTexts", "there already is an account \"%1\""),
    QT_TRANSLATE_NOOP("CoreTexts", "no usable account \"%1\""),
    QT_TRANSLATE_NOOP("CoreTexts", "account %1 is only for fetching"),
    QT_TRANSLATE_NOOP("CoreTexts", "bad user name or password"),
    QT_TRANSLATE_NOOP("CoreTexts", "neither for fetching nor for sending"),
    QT_TRANSLATE_NOOP("CoreTexts", "STARTTLS is not supported with POP3"),
    QT_TRANSLATE_NOOP("CoreTexts", "no address to send from"),
    QT_TRANSLATE_NOOP("CoreTexts", "bad address \"%1\""),
    QT_TRANSLATE_NOOP("CoreTexts", "server \"%1\" must be HOST:PORT"),
    QT_TRANSLATE_NOOP("CoreTexts", "the password would be sent unencrypted; that is only allowed to 127.0.0.1"),
    QT_TRANSLATE_NOOP("CoreTexts", "only another device has the password of account %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "the password of account %1 is missing. Remove the account and add it again"),
    QT_TRANSLATE_NOOP("CoreTexts", "only %1 has the password, so this can only be changed there"),
    QT_TRANSLATE_NOOP("CoreTexts", "only %1 has the password, so it sends"),
    QT_TRANSLATE_NOOP("CoreTexts", "only the other device has the password"),
    QT_TRANSLATE_NOOP("CoreTexts", "no password"),
    QT_TRANSLATE_NOOP("CoreTexts", "it is not decided yet which device sends it"),
    QT_TRANSLATE_NOOP("CoreTexts", "this device already sends it"),
    QT_TRANSLATE_NOOP("CoreTexts", "it is not to be sent"),
    // Files
    QT_TRANSLATE_NOOP("CoreTexts", "%1 is not a file"),
    QT_TRANSLATE_NOOP("CoreTexts", "%1 is empty"),
    QT_TRANSLATE_NOOP("CoreTexts", "%1 is larger than %2 MB"),
    QT_TRANSLATE_NOOP("CoreTexts", "choose up to %1 files"),
    QT_TRANSLATE_NOOP("CoreTexts", "the file changed while it was sent"),
    QT_TRANSLATE_NOOP("CoreTexts", "that file is gone"),
    QT_TRANSLATE_NOOP("CoreTexts", "only %1 of %2 parts are here so far"),
    QT_TRANSLATE_NOOP("CoreTexts", "that is no picture"),
    QT_TRANSLATE_NOOP("CoreTexts", "that cannot be played"),
    QT_TRANSLATE_NOOP("CoreTexts", "that picture is gone"),
    QT_TRANSLATE_NOOP("CoreTexts", "that picture cannot be used: %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "there is no folder for downloads"),
    QT_TRANSLATE_NOOP("CoreTexts", "content is no longer available"),
    QT_TRANSLATE_NOOP("CoreTexts", "that is needed on all devices"),
    QT_TRANSLATE_NOOP("CoreTexts", "%1 cannot be left out"),
    QT_TRANSLATE_NOOP("CoreTexts", "none of your other devices is connected now"),
    QT_TRANSLATE_NOOP("CoreTexts", "none of the connected devices has that file any more"),
    QT_TRANSLATE_NOOP("CoreTexts", "%1 was not deleted, or there is a new file of that name"),
    QT_TRANSLATE_NOOP("CoreTexts", "there is no room to keep the file as it is now"),
    // Conversations and groups
    QT_TRANSLATE_NOOP("CoreTexts", "that message is gone"),
    QT_TRANSLATE_NOOP("CoreTexts", "the conversation is full"),
    QT_TRANSLATE_NOOP("CoreTexts", "only who wrote a message can delete it"),
    QT_TRANSLATE_NOOP("CoreTexts", "tick \"Connect directly\" for that person first"),
    QT_TRANSLATE_NOOP("CoreTexts", "tick \"Connect directly\" for them first"),
    QT_TRANSLATE_NOOP("CoreTexts", "that post is gone"),
    QT_TRANSLATE_NOOP("CoreTexts", "that group is gone"),
    QT_TRANSLATE_NOOP("CoreTexts", "that is not a group"),
    QT_TRANSLATE_NOOP("CoreTexts", "subscribe to the group first"),
    QT_TRANSLATE_NOOP("CoreTexts", "only who wrote a post, or the owner of the group, can delete it"),
    QT_TRANSLATE_NOOP("CoreTexts", "do that on a device that has the group"),
    QT_TRANSLATE_NOOP("CoreTexts", "only the owner of a group can do that"),
    QT_TRANSLATE_NOOP("CoreTexts", "no device that is connected has that group"),
    QT_TRANSLATE_NOOP("CoreTexts", "choose between %1 MB and 1000000 MB"),
    // Calendars and contacts
    QT_TRANSLATE_NOOP("CoreTexts", "of all calendars together, only the times can be shared"),
    QT_TRANSLATE_NOOP("CoreTexts", "there is no such calendar or address book"),
    QT_TRANSLATE_NOOP("CoreTexts", "only its owner can share it"),
    QT_TRANSLATE_NOOP("CoreTexts", "that is not shared with you"),
    QT_TRANSLATE_NOOP("CoreTexts", "that is only possible in private groups, as anybody can read the others"),
    QT_TRANSLATE_NOOP("CoreTexts", "switch on first that your contacts are shown in the phone's apps"),
    QT_TRANSLATE_NOOP("CoreTexts", "that contact is gone"),
    QT_TRANSLATE_NOOP("CoreTexts", "that contact has no name"),
    QT_TRANSLATE_NOOP("CoreTexts", "that contact is too large"),
    QT_TRANSLATE_NOOP("CoreTexts", "there is no contact in that message"),
    // What devices do for each other
    QT_TRANSLATE_NOOP("CoreTexts", "there is no text or picture on the clipboard"),
    QT_TRANSLATE_NOOP("CoreTexts", "that is too long for the clipboard; send it as a file"),
    QT_TRANSLATE_NOOP("CoreTexts", "that is not a telephone number"),
    QT_TRANSLATE_NOOP("CoreTexts", "that device cannot ring"),
    QT_TRANSLATE_NOOP("CoreTexts", "that notification has changed, or is gone"),
    QT_TRANSLATE_NOOP("CoreTexts", "there is no such command"),
    QT_TRANSLATE_NOOP("CoreTexts", "there are too many commands"),
    QT_TRANSLATE_NOOP("CoreTexts", "that command is too long"),
    QT_TRANSLATE_NOOP("CoreTexts", "the command failed: %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "that player is gone"),
    QT_TRANSLATE_NOOP("CoreTexts", "that loudspeaker is gone"),
    QT_TRANSLATE_NOOP("CoreTexts", "this device cannot give its sound to others"),
    QT_TRANSLATE_NOOP("CoreTexts", "this device cannot play sound"),
    QT_TRANSLATE_NOOP("CoreTexts", "it plays the sound of this device already"),
    QT_TRANSLATE_NOOP("CoreTexts", "there is no sound between these devices"),
    QT_TRANSLATE_NOOP("CoreTexts", "%1 sees this screen already"),
    QT_TRANSLATE_NOOP("CoreTexts", "that device has an older version, which cannot show screens"),
    QT_TRANSLATE_NOOP("CoreTexts", "that device does not ask any more"),
    QT_TRANSLATE_NOOP("CoreTexts", "this device cannot show the screens of others"),
    QT_TRANSLATE_NOOP("CoreTexts", "that device sees the screen of this one already"),
    QT_TRANSLATE_NOOP("CoreTexts", "its screen is not seen now"),
    QT_TRANSLATE_NOOP("CoreTexts", "It is not allowed there. That can be changed there, on the page about you."),
    QT_TRANSLATE_NOOP("CoreTexts", "It was not allowed there, or nobody answered."),
    QT_TRANSLATE_NOOP("CoreTexts", "that device cannot be controlled"),
    QT_TRANSLATE_NOOP("CoreTexts", "the desktop has ended it"),
    // Ports and tunnels
    QT_TRANSLATE_NOOP("CoreTexts", "a port is a number from 1 to 65535"),
    QT_TRANSLATE_NOOP("CoreTexts", "the two ports have to be different"),
    QT_TRANSLATE_NOOP("CoreTexts", "it was started with -%1, which goes before this"),
    QT_TRANSLATE_NOOP("CoreTexts", "there already is a tunnel at %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "there is no tunnel at %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "%1 is allowed for all devices; take that back first"),
    QT_TRANSLATE_NOOP("CoreTexts", "%1 can be reached by other devices, use 127.0.0.1"),
};

static const char *const notes[] = {
    QT_TRANSLATE_NOOP("CoreTexts", "Your answer was not sent"),
    QT_TRANSLATE_NOOP("CoreTexts", "Your answer was sent to %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "Your answer was not sent to %1"),
    QT_TRANSLATE_NOOP("CoreTexts", "%1 does not know your answer"),
    QT_TRANSLATE_NOOP("CoreTexts", "%1 wants to connect"),
    QT_TRANSLATE_NOOP("CoreTexts", "Storage is nearly full"),
    QT_TRANSLATE_NOOP("CoreTexts", "Large files are not fetched until there is more space."),
    QT_TRANSLATE_NOOP("CoreTexts", "Battery is low"),
    QT_TRANSLATE_NOOP("CoreTexts", "%1 % left."),
    QT_TRANSLATE_NOOP("CoreTexts", "Sent you a file"),
    QT_TRANSLATE_NOOP("CoreTexts", "%1\nIt is with your downloads."),
    QT_TRANSLATE_NOOP("CoreTexts", "Sent you its clipboard"),
    QT_TRANSLATE_NOOP("CoreTexts", "Share the clipboard automatically?"),
    QT_TRANSLATE_NOOP("CoreTexts", "Text that you copy on one of the two devices then goes to the other at once. You can answer in PersonalSync."),
    QT_TRANSLATE_NOOP("CoreTexts", "Mail is waiting for you"),
    QT_TRANSLATE_NOOP("CoreTexts", "Choose the account to send it with."),
    QT_TRANSLATE_NOOP("CoreTexts", "Open PersonalSync to answer."),
    QT_TRANSLATE_NOOP("CoreTexts", "Shows you their screen"),
    QT_TRANSLATE_NOOP("CoreTexts", "Open PersonalSync to see it."),
    QT_TRANSLATE_NOOP("CoreTexts", "Sees this screen now"),
    QT_TRANSLATE_NOOP("CoreTexts", "Controls this computer"),
    QT_TRANSLATE_NOOP("CoreTexts", "The PersonalSync window has a button to stop it."),
    QT_TRANSLATE_NOOP("CoreTexts", "Your desktop will ask each time"),
    QT_TRANSLATE_NOOP("CoreTexts", "Nobody can use that while you are away. To change it, switch the permission off and on again, and let the desktop remember your answer."),
    QT_TRANSLATE_NOOP("CoreTexts", "The mouse cannot go there"),
    QT_TRANSLATE_NOOP("CoreTexts", "It cannot be controlled, so this was switched off."),
    QT_TRANSLATE_NOOP("CoreTexts", "The phone did not do that"),
    QT_TRANSLATE_NOOP("CoreTexts", "Unknown number"),
    QT_TRANSLATE_NOOP("CoreTexts", "%1 missed calls"),
};

struct Pattern {
    const char *text;
    QRegularExpression match;
};

template <size_t n> static QList<Pattern> patterns(const char *const (&texts)[n]) {
    QList<Pattern> out;
    for (const char *t : texts) {
        QString s = QRegularExpression::escape(QString::fromUtf8(t));
        s.replace("\\%1", "(.+)").replace("\\%2", "(.+)");
        out.append({t, QRegularExpression(QRegularExpression::anchoredPattern(s), QRegularExpression::DotMatchesEverythingOption)});
    }
    return out;
}

// Returns nothing if the text is not known.
static QString find(const QList<Pattern> &list, const QString &text) {
    for (const Pattern &p : list) {
        const auto m = p.match.match(text);
        if (!m.hasMatch())
            continue;
        const QString t = QCoreApplication::translate("CoreTexts", p.text);
        if (m.lastCapturedIndex() == 2)
            return t.arg(m.captured(1), m.captured(2)); // both at once, as the first may have a %2 in it
        if (m.lastCapturedIndex() == 1)
            return t.arg(QByteArray(p.text).endsWith(": %1") ? coreText(m.captured(1)) : m.captured(1));
        return t;
    }
    return {};
}

QString coreText(const QString &text) {
    static const QList<Pattern> list = patterns(errors);
    if (text.isEmpty())
        return text;
    if (const QString t = find(list, text); !t.isEmpty())
        return t;
    // Several errors have a line each.
    if (text.contains('\n')) {
        QStringList lines = text.split('\n');
        for (QString &l : lines)
            l = coreText(l);
        return lines.join('\n');
    }
    // The name of a file or service may come first.
    if (const auto i = text.indexOf(": "); i >= 0)
        return text.left(i + 2) + coreText(text.mid(i + 2));
    return text;
}

QString coreNote(const QString &text) {
    static const QList<Pattern> list = patterns(notes);
    const QString t = find(list, text);
    return t.isEmpty() ? text : t;
}

QJsonValue coreProblems(const QJsonValue &v) {
    static const QStringList keys{"problem", "tlsProblem", "shareProblem", "fetching", "sending"};
    if (v.isArray()) {
        QJsonArray a = v.toArray();
        for (qsizetype i = 0; i < a.size(); i++)
            if (a[i].isObject())
                a[i] = coreProblems(a[i]);
        return a;
    }
    if (!v.isObject())
        return v;
    QJsonObject o = v.toObject();
    for (auto i = o.begin(); i != o.end(); ++i) {
        const QJsonValue x = i.value();
        if (x.isString() && keys.contains(i.key()))
            i.value() = coreText(x.toString());
        else if (x.isObject() || x.isArray())
            i.value() = coreProblems(x);
    }
    // How far linking a device has got.
    if (QJsonObject p = o.value("pair").toObject(); p["text"].isString()) {
        p["text"] = coreText(p["text"].toString());
        o["pair"] = p;
    }
    return o;
}
