import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: page
    contentWidth: availableWidth
    readonly property var s: core.state

    function how(via) {
        if (via.length === 0)
            return qsTr("Not connected")
        if (via.indexOf("lan") >= 0 || via.indexOf("tcp") >= 0)
            return qsTr("Connected on the local network")
        return qsTr("Connected through Tor")
    }

    ColumnLayout {
        width: page.availableWidth
        spacing: 12

        Card {
            Layout.margins: 12
            Layout.bottomMargin: 0
            visible: page.s.removed === true
            Note {
                Layout.fillWidth: true
                font.bold: true
                text: qsTr("Another of your devices has removed this one from the group. Pair it again to use it.")
            }
        }

        Card {
            Layout.margins: 12
            Layout.bottomMargin: 0
            visible: page.s.space !== undefined && page.s.space.low
            Note {
                Layout.fillWidth: true
                font.bold: true
                text: qsTr("Storage is nearly full. Large files are not fetched until there is more space. Settings can leave out folders or large files on this device.")
            }
        }

        Card {
            Layout.margins: 12
            Layout.bottomMargin: 0
            visible: page.s.useTor === true && page.s.tor.ready !== true
            Note {
                Layout.fillWidth: true
                text: page.s.tor && page.s.tor.problem ? qsTr("Tor: %1").arg(page.s.tor.problem)
                                                       : qsTr("Connecting to Tor. Until then only devices on the same network can be reached.")
            }
            ProgressBar {
                Layout.fillWidth: true
                from: 0; to: 100
                value: page.s.tor ? page.s.tor.percent : 0
            }
        }

        Note {
            Layout.fillWidth: true
            Layout.margins: 24
            horizontalAlignment: Text.AlignHCenter
            visible: page.s.devices !== undefined && page.s.devices.length === 0
            text: qsTr("No other devices yet.\n\nInstall PersonalSync on another device of yours. Show the code on one of them and read it with the other.")
        }

        Item { visible: page.s.devices !== undefined && page.s.devices.length > 0 }
        Repeater {
            // By id, so that a slider being moved stays.
            model: (page.s.devices || []).map(d => d.id)
            Card {
                id: card
                required property string modelData
                readonly property var device: (page.s.devices || []).find(d => d.id === modelData) || ({ id: "", name: "", via: [] })
                readonly property bool linked: device.via.length > 0
                readonly property var battery: device.battery
                Layout.leftMargin: 12
                Layout.rightMargin: 12
                DropArea {
                    parent: card
                    anchors.fill: parent
                    enabled: core.desktop && card.linked
                    onEntered: drag => drag.accepted = drag.hasUrls
                    onDropped: drop => { drop.accept(Qt.CopyAction); core.sendFiles(card.device.id, drop.urls) }
                    Rectangle { anchors.fill: parent; visible: parent.containsDrag; color: "transparent"; border.width: 2; border.color: "#2e9e6b" }
                }
                RowLayout {
                    Layout.fillWidth: true
                    Rectangle {
                        implicitWidth: 12; implicitHeight: 12; radius: 6
                        color: card.device.via.length > 0 ? "#2e9e6b" : "#999999"
                    }
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 0
                        Note { Layout.fillWidth: true; font.bold: true; text: card.device.name; textFormat: Text.PlainText }
                        Note { Layout.fillWidth: true; minor: true; text: page.how(card.device.via) + (card.battery ? "  \u00b7  " + (card.battery.charging ? qsTr("%1 %, charging") : qsTr("%1 %")).arg(card.battery.percent) : "") }
                    }
                    ToolButton {
                        text: "\u22ee"
                        Accessible.name: qsTr("More about %1").arg(card.device.name)
                        onClicked: window.about(card.device)
                    }
                }
                ColumnLayout {
                    id: phone
                    readonly property var now: card.device.phone || { phase: "" }
                    readonly property string who: now.name || now.number || qsTr("Unknown number")
                    visible: now.phase !== ""
                    function tell(action) { window.ask("call.do", { id: card.device.id, action: action }) }
                    Note { Layout.fillWidth: true; font.bold: true; textFormat: Text.PlainText; text: phone.now.phase === "ringing" ? qsTr("%1 is calling").arg(phone.who) : qsTr("On the phone: %1").arg(phone.who) }
                    Note { Layout.fillWidth: true; minor: true; text: qsTr("You speak on the phone itself.") }
                    RowLayout {
                        Button { visible: phone.now.phase === "ringing"; text: qsTr("Answer"); onClicked: phone.tell("answer") }
                        Button { visible: phone.now.phase === "ringing"; text: qsTr("Reject"); onClicked: phone.tell("reject") }
                        Button { visible: phone.now.phase === "ringing"; text: qsTr("Mute"); onClicked: phone.tell("mute") }
                        Button { visible: phone.now.phase === "active"; text: qsTr("Hang up"); onClicked: phone.tell("end") }
                    }
                }
                Repeater {
                    // By name, so that a slider being moved stays.
                    model: (card.device.players || []).map(p => p.id)
                    ColumnLayout {
                        id: player
                        required property string modelData
                        readonly property var now: (card.device.players || []).find(p => p.id === modelData) || ({})
                        function tell(action, value) { window.ask("media.do", { id: card.device.id, key: modelData, action: action, value: value || 0 }) }
                        RowLayout {
                            spacing: 8
                            Thumb { Layout.preferredWidth: side; Layout.preferredHeight: side; device: card.device.id; key: player.now.cover || ""; Accessible.name: qsTr("Cover") }
                            Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: [player.now.title, player.now.artist].filter(x => x).join("  \u00b7  ") || player.now.name || "" }
                        }
                        RowLayout {
                            Button { visible: player.now.canPrevious === true; text: qsTr("Previous"); onClicked: player.tell("previous") }
                            Button { text: player.now.playing ? qsTr("Pause") : qsTr("Play"); onClicked: player.tell("play") }
                            Button { visible: player.now.canNext === true; text: qsTr("Next"); onClicked: player.tell("next") }
                            Slider {
                                id: volume
                                Layout.fillWidth: true
                                visible: player.now.volume >= 0
                                from: 0; to: 100; stepSize: 1
                                Accessible.name: qsTr("Volume of %1").arg(player.now.name || "")
                                onMoved: hold.restart()
                                Binding on value { when: !volume.pressed && !hold.running; value: player.now.volume || 0 }
                                Timer { id: hold; interval: 200; onTriggered: player.tell("volume", Math.round(volume.value)) }
                            }
                        }
                        RowLayout {
                            id: place
                            property real at: 0 // seconds
                            property real began: 0
                            readonly property int length: player.now.length || 0
                            visible: length > 0
                            function clock(s) {
                                const h = Math.floor(s / 3600), m = Math.floor(s / 60) % 60, two = n => (n < 10 ? "0" : "") + n
                                return (h ? h + ":" + two(m) : m) + ":" + two(Math.floor(s) % 60)
                            }
                            function look() { at = Math.min(length, (player.now.position || 0) + (player.now.playing ? (Date.now() - began) / 1000 : 0)) }
                            Connections {
                                target: player
                                function onNowChanged() { place.began = Date.now(); place.look() }
                            }
                            Component.onCompleted: { began = Date.now(); look() }
                            Timer { interval: 1000; repeat: true; running: place.visible && player.now.playing === true; onTriggered: place.look() }
                            Note { minor: true; text: place.clock(jump.pressed || letGo.running || jumped.running ? jump.value : place.at) }
                            Slider {
                                id: jump
                                Layout.fillWidth: true
                                enabled: player.now.canSeek === true
                                from: 0; to: Math.max(1, place.length); stepSize: 1
                                Accessible.name: qsTr("Place in %1").arg(player.now.title || "")
                                // Only where it is let go: each jump can be heard.
                                onMoved: letGo.restart()
                                Timer { id: letGo; interval: 300; onTriggered: if (jump.pressed) restart(); else { player.tell("seek", Math.round(jump.value)); jumped.restart() } }
                                Binding on value { when: !jump.pressed && !letGo.running && !jumped.running; value: place.at }
                                Timer { id: jumped; interval: 3000 } // until the player says so itself
                            }
                            Note { minor: true; text: place.clock(place.length) }
                        }
                        Note { Layout.fillWidth: true; minor: true; visible: !!player.now.title; textFormat: Text.PlainText; text: player.now.name || "" }
                    }
                }
                RowLayout {
                    id: speakers
                    readonly property var all: card.device.speakers || []
                    readonly property var used: all.find(s => s.used) || ({})
                    readonly property string names: JSON.stringify(all.map(s => s.name))
                    visible: all.length > 0
                    function tell(id, action, value) { window.ask("media.do", { id: card.device.id, key: id, action: action, value: value }) }
                    ComboBox {
                        id: which
                        Layout.fillWidth: true
                        Layout.preferredWidth: 1
                        Accessible.name: qsTr("Loudspeaker")
                        model: JSON.parse(speakers.names).map(window.plain)
                        onActivated: i => speakers.tell(speakers.all[i].id, "speaker", 0)
                        Binding on currentIndex { value: speakers.all.findIndex(s => s.used) }
                    }
                    Button {
                        visible: !!speakers.used.id
                        text: speakers.used.silent ? qsTr("Unmute") : qsTr("Mute")
                        onClicked: speakers.tell(speakers.used.id, "silent", speakers.used.silent ? 0 : 1)
                    }
                    Slider {
                        id: loud
                        Layout.fillWidth: true
                        Layout.preferredWidth: 1
                        visible: !!speakers.used.id
                        from: 0; to: 100; stepSize: 1
                        Accessible.name: qsTr("Volume of %1").arg(speakers.used.name || "")
                        onMoved: sent.restart()
                        Binding on value { when: !loud.pressed && !sent.running; value: speakers.used.volume || 0 }
                        Timer { id: sent; interval: 200; onTriggered: speakers.tell(speakers.used.id, "loud", Math.round(loud.value)) }
                    }
                }
                RowLayout {
                    visible: card.device.heard === true || card.device.hears === true
                    Note { Layout.fillWidth: true; text: card.device.heard ? qsTr("Its sound plays here.") : qsTr("The sound of this device plays there.") }
                    Button { text: qsTr("Stop"); Accessible.name: qsTr("Stop the sound"); onClicked: window.ask("sound", { id: card.device.id, action: "stop" }) }
                }
                ColumnLayout {
                    visible: card.device.asksClip === true
                    Note { Layout.fillWidth: true; font.bold: true; text: qsTr("Share the clipboard with it automatically?") }
                    Note { Layout.fillWidth: true; minor: true; text: core.desktop ? qsTr("It has switched that on. Text that you copy here then goes there at once.") : qsTr("It has switched that on. Text that you copy there then comes here at once.") }
                    RowLayout {
                        Button { text: qsTr("Yes"); onClicked: window.ask("clipboard.share", { id: card.device.id, yes: true }) }
                        Button { text: qsTr("No"); onClicked: window.ask("clipboard.share", { id: card.device.id }) }
                    }
                }
                RowLayout {
                    visible: card.device.controls === true
                    Note { Layout.fillWidth: true; font.bold: true; text: core.desktop ? qsTr("It controls this computer now.") : qsTr("It controls this phone now.") }
                    Button { text: qsTr("Stop"); onClicked: window.ask("control.stop", { id: card.device.id }) }
                }
                RowLayout {
                    visible: !!card.device.side && core.state.canShare === true
                    Note { Layout.fillWidth: true; minor: true; text: ({ left: qsTr("Push the pointer over the left edge to go there."), right: qsTr("Push the pointer over the right edge to go there."), above: qsTr("Push the pointer over the upper edge to go there."), below: qsTr("Push the pointer over the lower edge to go there.") })[card.device.side] || "" }
                    Button { text: qsTr("Stop"); Accessible.name: qsTr("Do not share the mouse with %1").arg(card.device.name); onClicked: window.ask("share", { id: card.device.id, side: "" }) }
                }
                Flow {
                    Layout.fillWidth: true
                    spacing: 6
                    visible: card.linked
                    Button { text: qsTr("Send files"); Accessible.name: qsTr("Send files to %1").arg(card.device.name); onClicked: core.pickFiles(card.device.id) }
                    Button {
                        text: qsTr("Send clipboard")
                        Accessible.name: qsTr("Send the clipboard to %1").arg(card.device.name)
                        onClicked: window.giveClip(card.device.id, (r, error) => window.say(error || qsTr("Sent")))
                    }
                    Button {
                        visible: card.device.mirrors === true
                        text: card.device.notes && card.device.notes.length ? qsTr("Notifications (%1)").arg(card.device.notes.length) : qsTr("Notifications")
                        onClicked: window.notes(card.device)
                    }
                    Button {
                        visible: (card.device.commands || []).length > 0
                        text: qsTr("Commands")
                        onClicked: menu.open()
                        Menu {
                            id: menu
                            y: parent.height
                            Repeater {
                                model: card.device.commands
                                MenuItem {
                                    required property string modelData
                                    text: window.plain(modelData)
                                    onTriggered: window.ask("command.run", { id: card.device.id, name: modelData }, () => window.say(qsTr("Done: %1").arg(modelData)))
                                }
                            }
                        }
                    }
                    Button { text: qsTr("Remote control"); Accessible.name: qsTr("Control %1").arg(card.device.name); onClicked: window.control(card.device) }
                }
            }
        }

        Repeater {
            model: page.s.transfers
            Card {
                id: file
                required property var modelData
                Layout.leftMargin: 12
                Layout.rightMargin: 12
                Note { Layout.fillWidth: true; textFormat: Text.PlainText; wrapMode: Text.WrapAnywhere; text: (file.modelData.out ? qsTr("Sending %1 to %2") : qsTr("Receiving %1 from %2")).arg(file.modelData.name).arg(file.modelData.device) }
                ProgressBar { Layout.fillWidth: true; from: 0; to: Math.max(1, file.modelData.size); value: file.modelData.done }
            }
        }

        RowLayout {
            Layout.margins: 12
            Layout.fillWidth: true
            Button { Layout.fillWidth: true; text: qsTr("Show code"); onClicked: window.pair("show") }
            Button { Layout.fillWidth: true; text: qsTr("Read code"); onClicked: window.pair("read") }
        }
    }
}
