import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

// Somebody in the address book.
ScrollView {
    id: page
    property string personId
    readonly property var person: (core.state.people || []).find(p => p.id === personId) || ({ devices: [] })
    readonly property string title: person.name || ""
    contentWidth: availableWidth
    onPersonChanged: if (!person.id && core.state.people) window.back()

    function first(id) {
        const l = page.person.devices.map(d => d.id).filter(d => d !== id)
        window.ask("person.order", { id: page.personId, list: [id].concat(l) })
    }

    property var collections: []
    function load() {
        core.call("collections", { kind: "calendars" }, a => core.call("collections", { kind: "contacts" }, b => {
            collections = (a || []).concat(b || []).filter(c => !c.level || c.level === "ended")
        }))
    }
    Component.onCompleted: load()

    ColumnLayout {
        width: page.availableWidth
        spacing: 12

        Card {
            Layout.margins: 12
            Layout.bottomMargin: 0
            CheckBox {
                Layout.fillWidth: true
                text: qsTr("Connect directly")
                checked: page.person.trusted === true
                onToggled: { window.ask("person.trust", { id: page.personId, yes: checked }); checked = Qt.binding(() => page.person.trusted === true) }
            }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Your devices connect once %1 has ticked this for you as well. It gives no access to your files, calendars or anything else.").arg(page.title); textFormat: Text.PlainText }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            CheckBox {
                Layout.fillWidth: true
                text: qsTr("Do not show their posts in groups")
                checked: page.person.ignored === true
                onToggled: { window.ask("person.ignore", { id: page.personId, yes: checked }); checked = Qt.binding(() => page.person.ignored === true) }
            }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("They do not hear of it, and others still see the posts.") }
        }

        Card {
            visible: page.person.trusted === true && (core.state.hasScreen === true || core.state.canWatch === true)
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("Screen") }
            Repeater {
                model: core.state.canWatch === true ? page.person.devices.filter(d => d.linked) : []
                Button {
                    required property var modelData
                    Layout.fillWidth: true
                    text: page.person.devices.length > 1 ? qsTr("Ask to see the screen of %1").arg(modelData.name) : qsTr("Ask to see their screen")
                    onClicked: window.watch(modelData.id, page.title)
                }
            }
            Repeater {
                model: core.state.hasScreen === true ? page.person.devices.filter(d => d.linked) : []
                Button {
                    required property var modelData
                    Layout.fillWidth: true
                    text: page.person.devices.length > 1 ? qsTr("Show them this screen, on %1").arg(modelData.name) : qsTr("Show them this screen")
                    onClicked: window.offerScreen(modelData.id, page.title)
                }
            }
            CheckBox {
                visible: core.state.hasScreen === true
                Layout.fillWidth: true
                text: qsTr("They may ask to see this screen")
                checked: page.person.mayAskScreen === true
                onToggled: { window.ask("person.screen", { id: page.personId, yes: checked }); checked = Qt.binding(() => page.person.mayAskScreen === true) }
            }
            Note { visible: core.state.hasScreen === true; Layout.fillWidth: true; minor: true; text: qsTr("You have to agree each time, on this device.") }
        }

        Card {
            visible: page.person.trusted === true
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("Mail to them") }
            ComboBox {
                readonly property var rules: ["direct", "only", "never"]
                Layout.fillWidth: true
                Accessible.name: qsTr("Mail to them")
                model: [qsTr("Straight to their devices if possible"), qsTr("Only straight to their devices"), qsTr("Always through the mail provider")]
                currentIndex: Math.max(0, rules.indexOf(page.person.mail))
                onActivated: i => { window.ask("person.mail", { id: page.personId, kind: rules[i] }); currentIndex = Qt.binding(() => Math.max(0, rules.indexOf(page.person.mail))) }
            }
            Note { Layout.fillWidth: true; minor: true; text: [qsTr("If none of their devices is online within 10 minutes, it goes through your mail provider."), qsTr("It waits until one of their devices is online."), qsTr("Choose this if they read their mail elsewhere.")][Math.max(0, ["direct", "only", "never"].indexOf(page.person.mail))] }
            Note { Layout.fillWidth: true; visible: (page.person.emails || []).length === 0; text: qsTr("There is no mail address in this contact. Add one with your address book program.") }
            Note { Layout.fillWidth: true; visible: (page.person.emails || []).some(e => e.claimed); text: qsTr("Tick the addresses that you know are theirs. Mail for the others goes through the provider.") }
            Repeater {
                model: (page.person.emails || []).length
                ColumnLayout {
                    id: address
                    required property int index
                    readonly property var modelData: (page.person.emails || [])[index] || ({ address: "" })
                    Layout.fillWidth: true
                    spacing: 0
                    CheckBox {
                        Layout.fillWidth: true
                        visible: address.modelData.claimed === true
                        text: address.modelData.address
                        checked: address.modelData.confirmed === true
                        onToggled: { window.ask("person.email", { id: page.personId, key: address.modelData.address, yes: checked }); checked = Qt.binding(() => address.modelData.confirmed === true) }
                    }
                    Note { Layout.fillWidth: true; visible: !address.modelData.claimed; textFormat: Text.PlainText; text: address.modelData.address }
                    Note { Layout.fillWidth: true; minor: true; visible: address.modelData.shared === true; text: qsTr("Another contact has this address too, so mail for it goes through the provider.") }
                }
            }
        }

        Card {
            visible: page.person.trusted === true
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("What you share") }
            Note { Layout.fillWidth: true; minor: true; textFormat: Text.PlainText; text: qsTr("%1 can keep a copy of what they see. If you stop, they get nothing new, but what they have stays with them.").arg(page.title) }
            Repeater {
                model: page.collections
                RowLayout {
                    id: give
                    required property var modelData
                    readonly property bool calendar: modelData.id.startsWith("calendars/")
                    readonly property var levels: calendar ? ["", "busy", "read", "full"] : ["", "read", "full"]
                    readonly property int level: Math.max(0, levels.indexOf((page.person.gives || {})[modelData.id] || ""))
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 0
                        Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: give.modelData.name }
                        Note { minor: true; text: give.calendar ? qsTr("Calendar") : qsTr("Address book") }
                    }
                    ComboBox {
                        Layout.preferredWidth: 190
                        Accessible.name: qsTr("How %1 is shared").arg(give.modelData.name)
                        model: give.calendar ? [qsTr("Not shared"), qsTr("Only when I am busy"), qsTr("To read"), qsTr("To read and change")] : [qsTr("Not shared"), qsTr("To read"), qsTr("To read and change")]
                        currentIndex: give.level
                        onActivated: i => { window.ask("person.share", { id: page.personId, folder: give.modelData.id, kind: give.levels[i] }); currentIndex = Qt.binding(() => give.level) }
                    }
                }
            }
            Repeater {
                model: page.person.through || []
                Note {
                    required property var modelData
                    readonly property var collection: page.collections.find(c => c.id === modelData.folder)
                    Layout.fillWidth: true
                    visible: !!collection
                    minor: true
                    textFormat: Text.PlainText
                    text: qsTr("As a member of \"%1\" they also get %2: %3").arg(modelData.group).arg(collection ? collection.name : "").arg(({ busy: qsTr("only when I am busy"), read: qsTr("to read"), full: qsTr("to read and change") })[modelData.level] || "")
                }
            }
        }

        Card {
            visible: (page.person.gets || []).length > 0
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("What they share with you") }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("Those with a tick are among your calendars and address books, on all your devices.") }
            Repeater {
                model: (page.person.gets || []).length // by number, as a new list would replace the row that is being clicked
                CheckBox {
                    id: got
                    required property int index
                    readonly property var modelData: (page.person.gets || [])[index] || ({ name: "", level: "read" })
                    Layout.fillWidth: true
                    text: modelData.name + " \u2013 " + ({ busy: qsTr("only when they are busy"), read: qsTr("to read"), full: qsTr("to read and change"), ended: qsTr("no longer shared") })[modelData.level]
                    checked: modelData.shown === true
                    onToggled: { window.ask("person.show", { id: page.personId, key: modelData.id, yes: checked }); checked = Qt.binding(() => got.modelData.shown === true) }
                }
            }
        }

        Card {
            Layout.leftMargin: 12
            Layout.rightMargin: 12
            Note { font.bold: true; text: qsTr("Devices") }
            Note { Layout.fillWidth: true; minor: true; text: qsTr("They are tried in this order. One that is always on should be the first.") }
            Repeater {
                model: page.person.devices
                RowLayout {
                    id: row
                    required property var modelData
                    required property int index
                    Rectangle { implicitWidth: 10; implicitHeight: 10; radius: 5; color: row.modelData.linked ? "#2e9e6b" : "#999999" }
                    Note { Layout.fillWidth: true; textFormat: Text.PlainText; text: row.modelData.name || qsTr("Device") }
                    Button { visible: row.index > 0; flat: true; text: qsTr("Try first"); onClicked: page.first(row.modelData.id) }
                }
            }
        }
    }
}
