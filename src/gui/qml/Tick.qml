import QtQuick
import QtQuick.Controls

// A box to tick, with a text that wraps, which not every style does by itself.
CheckBox {
    Component.onCompleted: if (contentItem && contentItem.wrapMode !== undefined) contentItem.wrapMode = Text.Wrap
}
