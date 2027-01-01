// Translates what the Go core says, which is always in English.
#pragma once

#include <QJsonValue>
#include <QString>

// Returns an error in the user's language, or as it is if it is not known.
QString coreText(const QString &text);
// Translates the problems in an answer, or in the state, and nothing else.
QJsonValue coreProblems(const QJsonValue &v);
