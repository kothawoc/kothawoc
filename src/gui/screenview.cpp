#include "screenview.h"

#include <QQuickWindow>
#include <QSGImageNode>
#include <QSGTexture>

#include "libpersonalsync.h"

ScreenView::ScreenView(QQuickItem *parent) : QQuickItem(parent) {
    setFlag(ItemHasContents);
    // One that nobody took may be of another device.
    int w, h;
    if (char *old = sg_picture(&w, &h))
        sg_free(old);
}

void ScreenView::take() {
    int w = 0, h = 0;
    char *points = sg_picture(&w, &h);
    if (!points)
        return;
    const QSize before = m_image.size();
    m_image = QImage(reinterpret_cast<uchar *>(points), w, h, 4 * w, QImage::Format_RGB32, [](void *p) { sg_free(static_cast<char *>(p)); }, points);
    m_new = true;
    if (before != m_image.size())
        emit sizeChanged();
    update();
}

void ScreenView::geometryChange(const QRectF &now, const QRectF &before) {
    QQuickItem::geometryChange(now, before);
    update();
}

QSGNode *ScreenView::updatePaintNode(QSGNode *old, UpdatePaintNodeData *) {
    if (m_image.isNull() || width() < 1 || height() < 1) {
        delete old;
        return nullptr;
    }
    auto *node = static_cast<QSGImageNode *>(old);
    if (!node) {
        node = window()->createImageNode();
        node->setOwnsTexture(true);
        node->setFiltering(QSGTexture::Linear);
        m_new = true;
    }
    if (m_new)
        node->setTexture(window()->createTextureFromImage(m_image, QQuickWindow::TextureIsOpaque));
    m_new = false;
    const QSizeF s = QSizeF(m_image.size()).scaled(QSizeF(width(), height()), Qt::KeepAspectRatio);
    node->setRect(QRectF((width() - s.width()) / 2, (height() - s.height()) / 2, s.width(), s.height()));
    return node;
}
