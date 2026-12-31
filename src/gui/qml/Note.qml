import QtQuick
import QtQuick.Controls

// Text that wraps.
Label {
    property bool minor: false
    wrapMode: Text.Wrap
    opacity: minor ? 0.7 : 1
    font.pointSize: Application.font.pointSize * (minor ? 0.95 : 1)
}
