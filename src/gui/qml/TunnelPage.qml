import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: page
    readonly property string title: qsTr("Tunnels")
    readonly property var s: core.state
    readonly property var devices: s.devices || []
    contentWidth: availableWidth

    function nameOf(id) {
        const d = devices.filter(x => x.id === id)
        return id === "all" ? qsTr("all your devices") : d.length ? d[0].name : id
    }

    ColumnLayout {
        width: page.availableWidth
        spacing: 12

        Card {
            Layout.margins: 12
            Layout.bottomMargin: 0
            Note { font.bold: true; text: qsTr("Others may reach, through this device") }
            Note {
                Layout.fillWidth: true
                minor: true
                text: qsTr("Nothing, unless you allow it here. Whoever controls an allowed device can use that program as if at this one.")
            }
            Repeater {
                model: page.s.allowed
                ColumnLayout {
                    id: rule
                    required property var modelData
                    Layout.fillWidth: true
                    Repeater {
                        model: rule.modelData.devices
                        RowLayout {
                            required property string modelData
                            Note { Layout.fillWidth: true; textFormat: Text.PlainText; wrapMode: Text.Wrap; text: qsTr("%1 by %2").arg(rule.modelData.target).arg(page.nameOf(modelData)) }
                            Button { text: qsTr("Forbid"); onClicked: window.ask("tunnel.deny", { target: rule.modelData.target, id: modelData }) }
                        }
                    }
                }
            }
            TextField { id: target; Layout.fillWidth: true; placeholderText: qsTr("Port, such as 8080, printer.lan:631, or udp:5353"); inputMethodHints: Qt.ImhUrlCharactersOnly }
            RowLayout {
                ComboBox {
                    id: who
                    Layout.fillWidth: true
                    model: page.devices.map(d => window.plain(d.name)).concat([qsTr("all your devices")])
                    currentIndex: -1
                    displayText: currentIndex < 0 ? qsTr("Which device?") : currentText
                }
                Button {
                    text: qsTr("Allow")
                    enabled: target.text.trim() !== "" && who.currentIndex >= 0
                    onClicked: window.ask("tunnel.allow", { target: target.text, id: page.devices.map(d => d.id).concat(["all"])[who.currentIndex] }, () => {
                        target.clear()
                        who.currentIndex = -1
                    })
                }
            }
        }

        Card {
            Layout.margins: 12
            Layout.topMargin: 0
            Note { font.bold: true; text: qsTr("From other devices, available here") }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Allow it on the other device first. Every program on this device can then use it.") }
            Repeater {
                model: page.s.tunnels
                ColumnLayout {
                    id: tunnel
                    required property var modelData
                    Layout.fillWidth: true
                    spacing: 2
                    RowLayout {
                        Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: qsTr("%1 here is %2 on %3").arg(tunnel.modelData.listen).arg(tunnel.modelData.target).arg(page.nameOf(tunnel.modelData.device)) }
                        Button { text: qsTr("Remove"); onClicked: window.ask("tunnel.remove", { listen: tunnel.modelData.listen }) }
                    }
                    Note { Layout.fillWidth: true; minor: true; visible: text !== ""; textFormat: Text.PlainText; text: tunnel.modelData.problem ? qsTr("Last try: %1").arg(tunnel.modelData.problem) : "" }
                }
            }
            ComboBox {
                id: device
                Layout.fillWidth: true
                model: page.devices.map(d => window.plain(d.name))
                currentIndex: -1
                displayText: currentIndex < 0 ? qsTr("Which device?") : currentText
            }
            TextField { id: there; Layout.fillWidth: true; placeholderText: qsTr("Port or address there, such as 8080 or udp:5353"); inputMethodHints: Qt.ImhUrlCharactersOnly }
            RowLayout {
                TextField { id: here; Layout.fillWidth: true; placeholderText: qsTr("Port here, such as 9000"); inputMethodHints: Qt.ImhDigitsOnly }
                Button {
                    text: qsTr("Add")
                    enabled: device.currentIndex >= 0 && there.text.trim() !== "" && here.text.trim() !== ""
                    onClicked: window.ask("tunnel.add", { listen: here.text, id: page.devices[device.currentIndex].id, target: there.text }, () => {
                        there.clear()
                        here.clear()
                    })
                }
            }
        }
    }
}
