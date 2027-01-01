import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// One calendar or address book, and how it is shared. The ID "calendars" stands
// for the times of all calendars together.
RowLayout {
    id: give
    property var collection: ({ id: "", name: "" })
    property var gives: ({})
    signal chosen(string level)
    readonly property bool together: collection.id === "calendars"
    readonly property bool calendar: collection.id.startsWith("calendars/")
    readonly property var levels: together ? ["", "busy"] : calendar ? ["", "busy", "read", "full"] : ["", "read", "full"]
    readonly property var names: ({ "": qsTr("Not shared"), busy: qsTr("Only when I am busy"), read: qsTr("To read"), full: qsTr("To read and change") })
    readonly property int level: Math.max(0, levels.indexOf((gives || {})[collection.id] || ""))
    ColumnLayout {
        Layout.fillWidth: true
        spacing: 0
        Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: give.together ? qsTr("All my calendars together") : give.collection.name }
        Note { Layout.fillWidth: true; minor: true; text: give.together ? qsTr("Also those that you make later") : give.calendar ? qsTr("Calendar") : qsTr("Address book") }
    }
    ComboBox {
        Layout.preferredWidth: 190
        Accessible.name: qsTr("How %1 is shared").arg(give.together ? qsTr("All my calendars together") : give.collection.name)
        model: give.levels.map(l => give.names[l])
        currentIndex: give.level
        onActivated: i => { give.chosen(give.levels[i]); currentIndex = Qt.binding(() => give.level) }
    }
}
