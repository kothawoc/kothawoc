import QtQuick
import QtQuick.Controls
import QtQuick.Layouts

ScrollView {
    id: page
    readonly property string title: qsTr("Add a mail account")
    contentWidth: availableWidth
    property bool busy: false

    ColumnLayout {
        width: page.availableWidth
        spacing: 8
        enabled: !page.busy

        Note { Layout.fillWidth: true; Layout.margins: 16; Layout.bottomMargin: 4; text: qsTr("Mail is copied from the account, and nothing is changed there unless you allow it in the settings. Many providers want an app password here, which you make in their settings.") }
        GridLayout {
            Layout.fillWidth: true
            Layout.margins: 16
            columns: 1
            Note { Layout.fillWidth: true; text: qsTr("Short name, such as \"work\"") }
            TextField { id: name; Layout.fillWidth: true; Accessible.name: qsTr("Short name"); inputMethodHints: Qt.ImhLowercaseOnly | Qt.ImhNoPredictiveText }
            Note { Layout.fillWidth: true; text: qsTr("User name, often the mail address") }
            TextField { id: user; Layout.fillWidth: true; Accessible.name: qsTr("User name"); inputMethodHints: Qt.ImhEmailCharactersOnly | Qt.ImhNoAutoUppercase }
            Note { Layout.fillWidth: true; text: qsTr("Password") }
            TextField { id: password; Layout.fillWidth: true; Accessible.name: qsTr("Password"); echoMode: TextInput.Password; inputMethodHints: Qt.ImhSensitiveData }
            Note { Layout.fillWidth: true; text: qsTr("Incoming mail") }
            ComboBox {
                id: kind
                Layout.fillWidth: true
                readonly property bool pop: currentIndex === 1
                model: [qsTr("IMAP"), qsTr("POP3")]
                Accessible.name: qsTr("How to fetch mail")
            }
            TextField { id: fetch; Layout.fillWidth: true; Accessible.name: qsTr("Server for incoming mail"); placeholderText: kind.pop ? "pop.example.org" : "imap.example.org"; inputMethodHints: Qt.ImhUrlCharactersOnly }
            ComboBox {
                id: days
                Layout.fillWidth: true
                readonly property var values: [0, 30, 90, 365]
                model: [qsTr("Fetch all mail"), qsTr("Only of the last 30 days"), qsTr("Only of the last 90 days"), qsTr("Only of the last year")]
                visible: fetch.text !== ""
                Accessible.name: qsTr("How much mail to fetch")
            }
            Note { Layout.fillWidth: true; text: qsTr("Outgoing mail (SMTP server)") }
            TextField { id: send; Layout.fillWidth: true; Accessible.name: qsTr("Server for outgoing mail"); placeholderText: "smtp.example.org"; inputMethodHints: Qt.ImhUrlCharactersOnly }
            Note { Layout.fillWidth: true; text: qsTr("Addresses to send from, if other than the user name") }
            TextField { id: addresses; Layout.fillWidth: true; Accessible.name: qsTr("Addresses to send from"); placeholderText: "ann@example.org, *@ann.example"; inputMethodHints: Qt.ImhEmailCharactersOnly }
            Tick { id: tor; Layout.fillWidth: true; text: qsTr("Connect only through Tor (some providers refuse that)") }
            Tick { id: only; Layout.fillWidth: true; text: qsTr("Keep the password on this device") }
        }
        Note { Layout.fillWidth: true; Layout.margins: 16; Layout.topMargin: 0; minor: true; text: only.checked ? qsTr("Only this device then fetches and sends mail for the account. The others get the mail from it.") : qsTr("The password is synced to all your devices.") }
        RowLayout {
            Layout.margins: 16
            Button {
                highlighted: true
                text: page.busy ? qsTr("Logging in\u2026") : qsTr("Add")
                enabled: name.text !== "" && user.text !== "" && (fetch.text !== "" || send.text !== "")
                onClicked: {
                    page.busy = true
                    core.call("account.add", { name: name.text, user: user.text, password: password.text, fetch: fetch.text, kind: kind.pop ? "pop3" : "imap", send: send.text,
                                               addresses: addresses.text.split(","), days: days.values[days.currentIndex], tor: tor.checked, only: only.checked }, (r, error) => {
                        page.busy = false
                        if (error)
                            window.say(error)
                        else
                            window.leave(page)
                    })
                }
            }
            BusyIndicator { running: page.busy; visible: running }
        }
    }
}
