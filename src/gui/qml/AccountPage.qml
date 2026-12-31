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

        Note { Layout.fillWidth: true; Layout.margins: 16; Layout.bottomMargin: 4; text: qsTr("Mail is copied from the account, and nothing is changed there. Many providers want an app password here, which you make in their settings.") }
        GridLayout {
            Layout.fillWidth: true
            Layout.margins: 16
            columns: 1
            Label { text: qsTr("Short name, such as \"work\"") }
            TextField { id: name; Layout.fillWidth: true; inputMethodHints: Qt.ImhLowercaseOnly | Qt.ImhNoPredictiveText }
            Label { text: qsTr("User name, often the mail address") }
            TextField { id: user; Layout.fillWidth: true; inputMethodHints: Qt.ImhEmailCharactersOnly | Qt.ImhNoAutoUppercase }
            Label { text: qsTr("Password") }
            TextField { id: password; Layout.fillWidth: true; echoMode: TextInput.Password; inputMethodHints: Qt.ImhSensitiveData }
            Label { text: qsTr("Incoming mail (IMAP server)") }
            TextField { id: fetch; Layout.fillWidth: true; placeholderText: "imap.example.org"; inputMethodHints: Qt.ImhUrlCharactersOnly }
            Label { text: qsTr("Outgoing mail (SMTP server)") }
            TextField { id: send; Layout.fillWidth: true; placeholderText: "smtp.example.org"; inputMethodHints: Qt.ImhUrlCharactersOnly }
            Label { text: qsTr("Addresses to send from, if other than the user name") }
            TextField { id: addresses; Layout.fillWidth: true; placeholderText: "ann@example.org, *@ann.example"; inputMethodHints: Qt.ImhEmailCharactersOnly }
        }
        Note { Layout.fillWidth: true; Layout.margins: 16; Layout.topMargin: 0; minor: true; text: qsTr("The password is synced to all your devices and stored there without encryption.") }
        RowLayout {
            Layout.margins: 16
            Button {
                highlighted: true
                text: page.busy ? qsTr("Logging in\u2026") : qsTr("Add")
                enabled: name.text !== "" && user.text !== "" && (fetch.text !== "" || send.text !== "")
                onClicked: {
                    page.busy = true
                    core.call("account.add", { name: name.text, user: user.text, password: password.text, fetch: fetch.text, send: send.text,
                                               addresses: addresses.text.split(",") }, (r, error) => {
                        page.busy = false
                        if (error)
                            window.say(error)
                        else
                            window.back()
                    })
                }
            }
            BusyIndicator { running: page.busy; visible: running }
        }
    }
}
