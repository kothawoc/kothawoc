import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// What the program is made of. The licences ask for these texts to come with it.
ColumnLayout {
    id: page
    readonly property string title: shown.replace(/_/g, "/") || qsTr("Licences")
    property string shown
    property var lines: []
    spacing: 0
    function show(name) {
        lines = core.licence(name)
        shown = name
        list.positionViewAtBeginning()
    }

    Note {
        Layout.fillWidth: true
        Layout.margins: 12
        visible: !page.shown
        text: qsTr("PersonalSync has the MIT licence and no warranty. It contains parts by many others, whose licences are here.")
    }
    Button { Layout.margins: 12; visible: page.shown; text: qsTr("All licences"); onClicked: page.shown = "" }
    ListView {
        visible: !page.shown
        Layout.fillWidth: true
        Layout.fillHeight: true
        clip: true
        model: core.licences()
        ScrollBar.vertical: ScrollBar {}
        delegate: ItemDelegate {
            required property string modelData
            width: ListView.view.width
            text: modelData.replace(/_/g, "/")
            onClicked: page.show(modelData)
        }
    }
    // Line by line, as one of them is very long.
    ListView {
        id: list
        visible: page.shown
        Layout.fillWidth: true
        Layout.fillHeight: true
        Layout.leftMargin: 12
        Layout.rightMargin: 12
        clip: true
        model: page.lines
        ScrollBar.vertical: ScrollBar {}
        delegate: Text {
            required property string modelData
            width: ListView.view.width
            wrapMode: Text.WrapAtWordBoundaryOrAnywhere
            textFormat: Text.PlainText
            color: palette.text
            text: modelData || " "
        }
    }
}
