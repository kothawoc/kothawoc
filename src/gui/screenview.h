// Shows the screen of another device.
#pragma once

#include <QImage>
#include <QQuickItem>
#include <QtQml/qqmlregistration.h>

class ScreenView : public QQuickItem {
    Q_OBJECT
    QML_ELEMENT
    // Of the picture; 0 before there is one.
    Q_PROPERTY(QSize size READ size NOTIFY sizeChanged)

public:
    explicit ScreenView(QQuickItem *parent = nullptr);
    QSize size() const { return m_image.size(); }
    // Takes the newest picture from the core.
    Q_INVOKABLE void take();

signals:
    void sizeChanged();

protected:
    QSGNode *updatePaintNode(QSGNode *old, UpdatePaintNodeData *) override;
    void geometryChange(const QRectF &now, const QRectF &before) override;

private:
    QImage m_image;
    bool m_new = false;
};
