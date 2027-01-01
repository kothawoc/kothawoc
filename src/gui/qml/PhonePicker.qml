import QtQuick.Dialogs

// Android's own way to choose files.
FileDialog {
    fileMode: FileDialog.OpenFiles
    onAccepted: core.chosen(selectedFiles)
    onRejected: core.chosen([])
}
