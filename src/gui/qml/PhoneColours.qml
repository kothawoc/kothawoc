import QtQuick
import QtQuick.Controls.Material

// Light or dark, for the style that is used on phones, which does not follow by itself.
Item {
    id: colours
    required property var on
    Binding { target: colours.on.Material; property: "theme"; value: theme.dark ? Material.Dark : Material.Light }
    Binding { target: colours.on.header.Material; property: "foreground"; value: "white" } // on the coloured bar
}
