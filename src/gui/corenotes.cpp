// Only for lupdate, which collects texts from here: the titles and texts of
// notifications, and their buttons, as the core has them in English. They are
// translated by i18n/i18n.go, as the core shows notifications without the window.
// src/app/coretexts_test.go checks that the core still has them all. It reads this
// file, so there is one text in each line.
#include <QtGlobal>

[[maybe_unused]] static const char *const notes[] = {
    QT_TRANSLATE_NOOP("CoreNotes", "Your reply was not sent"),
    QT_TRANSLATE_NOOP("CoreNotes", "Your reply was sent to %1"),
    QT_TRANSLATE_NOOP("CoreNotes", "Your reply was not sent to %1"),
    QT_TRANSLATE_NOOP("CoreNotes", "%1 does not know your reply"),
    QT_TRANSLATE_NOOP("CoreNotes", "%1 wants to connect"),
    QT_TRANSLATE_NOOP("CoreNotes", "Storage is nearly full"),
    QT_TRANSLATE_NOOP("CoreNotes", "Large files are not fetched until there is more space."),
    QT_TRANSLATE_NOOP("CoreNotes", "Battery is low"),
    QT_TRANSLATE_NOOP("CoreNotes", "%1 % left."),
    QT_TRANSLATE_NOOP("CoreNotes", "Sent you a file"),
    QT_TRANSLATE_NOOP("CoreNotes", "%1\nIt is with your downloads."),
    QT_TRANSLATE_NOOP("CoreNotes", "Sent you its clipboard"),
    QT_TRANSLATE_NOOP("CoreNotes", "Share the clipboard automatically?"),
    QT_TRANSLATE_NOOP("CoreNotes", "Text that you copy on one of the two devices then goes to the other at once. You can answer in PersonalSync."),
    QT_TRANSLATE_NOOP("CoreNotes", "Mail is waiting for you"),
    QT_TRANSLATE_NOOP("CoreNotes", "Choose the account to send it with."),
    QT_TRANSLATE_NOOP("CoreNotes", "Open PersonalSync to answer."),
    QT_TRANSLATE_NOOP("CoreNotes", "Shows you their screen"),
    QT_TRANSLATE_NOOP("CoreNotes", "Open PersonalSync to see it."),
    QT_TRANSLATE_NOOP("CoreNotes", "Sees this screen now"),
    QT_TRANSLATE_NOOP("CoreNotes", "Controls this computer"),
    QT_TRANSLATE_NOOP("CoreNotes", "The PersonalSync window has a button to stop it."),
    QT_TRANSLATE_NOOP("CoreNotes", "Your desktop will ask each time"),
    QT_TRANSLATE_NOOP("CoreNotes", "Nobody can use that while you are away. To change it, switch the permission off and on again, and let the desktop remember your answer."),
    QT_TRANSLATE_NOOP("CoreNotes", "The mouse cannot go there"),
    QT_TRANSLATE_NOOP("CoreNotes", "It cannot be controlled, so this was switched off."),
    QT_TRANSLATE_NOOP("CoreNotes", "The phone did not do that"),
    QT_TRANSLATE_NOOP("CoreNotes", "Unknown number"),
    QT_TRANSLATE_NOOP("CoreNotes", "%1 missed calls"),
    QT_TRANSLATE_NOOP("CoreNotes", "Is calling."),
    QT_TRANSLATE_NOOP("CoreNotes", "Is calling. %1"),
    QT_TRANSLATE_NOOP("CoreNotes", "On the phone. You speak there."),
    QT_TRANSLATE_NOOP("CoreNotes", "On the phone. You speak there. %1"),
    QT_TRANSLATE_NOOP("CoreNotes", "Called, and was not answered."),
    QT_TRANSLATE_NOOP("CoreNotes", "Called, and was not answered. %1"),
    QT_TRANSLATE_NOOP("CoreNotes", "Called at %1, and was not answered."),
    QT_TRANSLATE_NOOP("CoreNotes", "Called at %1, and was not answered. %2"),
    QT_TRANSLATE_NOOP("CoreNotes", "That did not work"),
    QT_TRANSLATE_NOOP("CoreNotes", "Wants to see this screen"),
    QT_TRANSLATE_NOOP("CoreNotes", "Wants to use the mouse and keyboard here"),
    QT_TRANSLATE_NOOP("CoreNotes", "Wants to hear what plays here"),
    QT_TRANSLATE_NOOP("CoreNotes", "%1\nIn PersonalSync you can have replies sent by mail: Settings, Calendars and address books."),
};

[[maybe_unused]] static const char *const buttons[] = {
    QT_TRANSLATE_NOOP("CoreButtons", "Answer"),
    QT_TRANSLATE_NOOP("CoreButtons", "Reject"),
    QT_TRANSLATE_NOOP("CoreButtons", "Mute"),
    QT_TRANSLATE_NOOP("CoreButtons", "Hang up"),
    QT_TRANSLATE_NOOP("CoreButtons", "Dismiss"),
    QT_TRANSLATE_NOOP("CoreButtons", "Yes"),
    QT_TRANSLATE_NOOP("CoreButtons", "No"),
    QT_TRANSLATE_NOOP("CoreButtons", "Reply"),
};
