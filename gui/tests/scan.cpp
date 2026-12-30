// Prints the pairing code in each picture given.
#include "../scanner.h"
#include <QGuiApplication>
#include <QImage>
#include <cstdio>

int main(int argc, char **argv) {
    int bad = 0;
    for (int i = 1; i < argc; i++) {
        const QString s = Scanner::read(QImage(argv[i]));
        bad += s.isEmpty();
        printf("%s: %s\n", argv[i], qPrintable(s));
    }
    return bad;
}
