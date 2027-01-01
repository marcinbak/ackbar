const LIGHTBOX_SCOPE_SELECTOR = '.chat-messages-container, .doc-viewer-container, .doc-viewer-content, .task-detail-deliverable-body, #mDeliverableMarkdownBody, .transcript-viewer-container, .transcript-messages';

let lightboxEl = null;
let lightboxItems = [];
let lightboxIndex = 0;
let lightboxOpenInApp = null;
let keydownBound = false;

export function isSafeMediaUrl(url) {
  if (typeof url !== 'string') return false;
  const trimmed = url.trim();
  if (!trimmed) return false;
  if (trimmed.startsWith('/')) return !trimmed.startsWith('//');
  try {
    const parsed = new URL(trimmed);
    return parsed.protocol === 'http:' || parsed.protocol === 'https:';
  } catch (_) {
    return false;
  }
}

function readItemFromCard(el) {
  if (!el || !el.dataset) return null;
  const url = el.dataset.lightboxUrl || '';
  if (!isSafeMediaUrl(url)) return null;
  const kind = el.dataset.lightboxKind === 'video' ? 'video' : 'image';
  return {
    kind,
    url,
    filePath: el.dataset.lightboxPath || '',
    filename: el.dataset.lightboxFilename || '',
    caption: el.dataset.lightboxCaption || '',
    mimeType: el.dataset.lightboxMime || (kind === 'video' ? 'video/mp4' : ''),
    session: el._lightboxSession || null,
    _sourceEl: el
  };
}

export function collectMediaItemsFromScope(anchorEl, fallbackItem = null) {
  const scope = anchorEl && typeof anchorEl.closest === 'function'
    ? anchorEl.closest(LIGHTBOX_SCOPE_SELECTOR)
    : null;

  const items = [];
  let startIndex = -1;

  if (scope && typeof scope.querySelectorAll === 'function') {
    const nodes = scope.querySelectorAll('[data-lightbox-media="true"]');
    nodes.forEach((node) => {
      const item = readItemFromCard(node);
      if (!item) return;
      if (node === anchorEl) {
        startIndex = items.length;
      }
      items.push(item);
    });
  }

  if (startIndex === -1 && fallbackItem && isSafeMediaUrl(fallbackItem.url)) {
    const matchIdx = items.findIndex((it) =>
      (fallbackItem.filePath && it.filePath && it.filePath === fallbackItem.filePath) ||
      it.url === fallbackItem.url
    );
    if (matchIdx !== -1) {
      startIndex = matchIdx;
      if (fallbackItem.preferFallbackUrl) {
        items[matchIdx].url = fallbackItem.url;
        if (fallbackItem.filePath) {
          for (const item of items) {
            if (item.filePath === fallbackItem.filePath) {
              item.url = fallbackItem.url;
            }
          }
        }
      }
    } else {
      startIndex = items.length;
      items.push({
        kind: fallbackItem.kind === 'video' ? 'video' : 'image',
        url: fallbackItem.url,
        filePath: fallbackItem.filePath || '',
        filename: fallbackItem.filename || '',
        caption: fallbackItem.caption || '',
        mimeType: fallbackItem.mimeType || (fallbackItem.kind === 'video' ? 'video/mp4' : ''),
        session: fallbackItem.session || null
      });
    }
  }

  if (startIndex === -1 && items.length > 0) {
    startIndex = 0;
  }

  return { items, startIndex };
}

function pauseActiveVideo() {
  if (!lightboxEl) return;
  const video = lightboxEl.querySelector('video');
  if (video && typeof video.pause === 'function') {
    try { video.pause(); } catch (_) {}
  }
}

function handleLightboxKeydown(e) {
  if (!lightboxEl || lightboxEl.style.display === 'none') return;
  if (e.key === 'Escape') {
    e.preventDefault();
    e.stopPropagation();
    closeMediaLightbox();
  } else if (e.key === 'ArrowLeft') {
    e.preventDefault();
    e.stopPropagation();
    navigateMediaLightbox(-1);
  } else if (e.key === 'ArrowRight') {
    e.preventDefault();
    e.stopPropagation();
    navigateMediaLightbox(1);
  } else if (e.key === 'Home') {
    e.preventDefault();
    e.stopPropagation();
    goToMediaLightboxIndex(0);
  } else if (e.key === 'End') {
    e.preventDefault();
    e.stopPropagation();
    goToMediaLightboxIndex(lightboxItems.length - 1);
  }
}

function ensureLightboxElement() {
  if (lightboxEl && document.body && document.body.contains(lightboxEl)) {
    return lightboxEl;
  }
  const existing = document.getElementById('mediaLightboxOverlay');
  if (existing) {
    lightboxEl = existing;
    return lightboxEl;
  }

  const overlay = document.createElement('div');
  overlay.id = 'mediaLightboxOverlay';
  overlay.className = 'media-lightbox-overlay';
  overlay.setAttribute('role', 'dialog');
  overlay.setAttribute('aria-modal', 'true');
  overlay.setAttribute('aria-label', 'Media Gallery');
  overlay.style.display = 'none';

  overlay.innerHTML = `
    <div class="media-lightbox-topbar">
      <div class="media-lightbox-meta">
        <span class="media-lightbox-kind-icon" data-role="kind-icon"></span>
        <span class="media-lightbox-filename" data-role="filename"></span>
        <span class="media-lightbox-counter" data-role="counter"></span>
      </div>
      <div class="media-lightbox-actions">
        <button type="button" class="media-lightbox-action-btn" data-action="browser" title="Open in New Browser Tab">Open in Browser</button>
        <button type="button" class="media-lightbox-action-btn" data-action="app" title="Open in Preview / System App">Open in Preview</button>
        <button type="button" class="media-lightbox-close-btn" data-action="close" aria-label="Close lightbox" title="Close (Esc)">✕</button>
      </div>
    </div>
    <div class="media-lightbox-stage" data-role="stage">
      <button type="button" class="media-lightbox-nav media-lightbox-prev" data-action="prev" aria-label="Previous media" title="Previous (←)">‹</button>
      <div class="media-lightbox-viewport" data-role="viewport"></div>
      <button type="button" class="media-lightbox-nav media-lightbox-next" data-action="next" aria-label="Next media" title="Next (→)">›</button>
    </div>
    <div class="media-lightbox-caption" data-role="caption" style="display: none;"></div>
    <div class="media-lightbox-strip" data-role="strip" style="display: none;"></div>
  `;

  overlay.addEventListener('click', (e) => {
    const target = e.target;
    if (target === overlay || (target && target.dataset && target.dataset.role === 'stage')) {
      closeMediaLightbox();
      return;
    }
    const btn = target && typeof target.closest === 'function' ? target.closest('button[data-action]') : null;
    if (!btn) return;
    e.stopPropagation();
    const action = btn.dataset.action;
    const current = lightboxItems[lightboxIndex];
    if (action === 'close') {
      closeMediaLightbox();
    } else if (action === 'prev') {
      navigateMediaLightbox(-1);
    } else if (action === 'next') {
      navigateMediaLightbox(1);
    } else if (action === 'browser' && current && isSafeMediaUrl(current.url)) {
      window.open(current.url, '_blank', 'noopener,noreferrer');
    } else if (action === 'app' && current && current.filePath && typeof lightboxOpenInApp === 'function') {
      const appTarget = current.kind === 'image' ? 'preview' : 'default';
      lightboxOpenInApp(current.filePath, current.session, appTarget);
    }
  });

  if (document.body) {
    document.body.appendChild(overlay);
  }
  lightboxEl = overlay;
  return lightboxEl;
}

function renderActiveLightboxItem() {
  if (!lightboxEl || lightboxItems.length === 0) return;
  const item = lightboxItems[lightboxIndex];
  if (!item) return;

  pauseActiveVideo();

  const iconEl = lightboxEl.querySelector('[data-role="kind-icon"]');
  const filenameEl = lightboxEl.querySelector('[data-role="filename"]');
  const counterEl = lightboxEl.querySelector('[data-role="counter"]');
  const appBtn = lightboxEl.querySelector('button[data-action="app"]');
  const prevBtn = lightboxEl.querySelector('button[data-action="prev"]');
  const nextBtn = lightboxEl.querySelector('button[data-action="next"]');
  const viewportEl = lightboxEl.querySelector('[data-role="viewport"]');
  const captionEl = lightboxEl.querySelector('[data-role="caption"]');
  const stripEl = lightboxEl.querySelector('[data-role="strip"]');

  if (iconEl) iconEl.textContent = item.kind === 'video' ? '🎬' : '🖼️';
  if (filenameEl) {
    filenameEl.textContent = item.filename || 'Media';
    filenameEl.title = item.filePath || item.filename || '';
  }
  if (counterEl) {
    counterEl.textContent = `${lightboxIndex + 1} / ${lightboxItems.length}`;
  }
  if (appBtn) {
    const canOpenInApp = Boolean(item.filePath && typeof lightboxOpenInApp === 'function');
    appBtn.style.display = canOpenInApp ? '' : 'none';
    appBtn.textContent = item.kind === 'image' ? 'Open in Preview' : 'Open in App';
  }

  const hasMultiple = lightboxItems.length > 1;
  if (prevBtn) {
    prevBtn.style.display = hasMultiple ? '' : 'none';
    prevBtn.disabled = lightboxIndex <= 0;
  }
  if (nextBtn) {
    nextBtn.style.display = hasMultiple ? '' : 'none';
    nextBtn.disabled = lightboxIndex >= lightboxItems.length - 1;
  }

  if (viewportEl) {
    viewportEl.innerHTML = '';
    if (item.kind === 'video') {
      const video = document.createElement('video');
      video.className = 'media-lightbox-video';
      video.controls = true;
      video.autoplay = true;
      video.playsInline = true;
      const source = document.createElement('source');
      source.src = item.url;
      source.type = item.mimeType || 'video/mp4';
      video.appendChild(source);
      viewportEl.appendChild(video);
    } else {
      const img = document.createElement('img');
      img.className = 'media-lightbox-img';
      img.src = item.url;
      img.alt = item.caption || item.filename || 'Image';
      viewportEl.appendChild(img);
    }
  }

  if (captionEl) {
    const cleanCaption = (item.caption || '').trim();
    if (cleanCaption && cleanCaption !== item.filename) {
      captionEl.textContent = cleanCaption;
      captionEl.style.display = '';
    } else {
      captionEl.textContent = '';
      captionEl.style.display = 'none';
    }
  }

  if (stripEl) {
    if (!hasMultiple) {
      stripEl.style.display = 'none';
      stripEl.innerHTML = '';
    } else {
      stripEl.style.display = '';
      stripEl.innerHTML = '';
      lightboxItems.forEach((entry, idx) => {
        const thumbBtn = document.createElement('button');
        thumbBtn.type = 'button';
        thumbBtn.className = `media-lightbox-thumb${idx === lightboxIndex ? ' active' : ''}`;
        thumbBtn.title = entry.filename || `Item ${idx + 1}`;
        thumbBtn.dataset.index = String(idx);
        if (entry.kind === 'video') {
          const badge = document.createElement('span');
          badge.className = 'media-lightbox-thumb-video';
          badge.textContent = '🎬';
          thumbBtn.appendChild(badge);
        } else {
          const thumbImg = document.createElement('img');
          thumbImg.src = entry.url;
          thumbImg.alt = entry.filename || '';
          thumbImg.loading = 'lazy';
          thumbBtn.appendChild(thumbImg);
        }
        thumbBtn.addEventListener('click', (ev) => {
          ev.stopPropagation();
          goToMediaLightboxIndex(idx);
        });
        stripEl.appendChild(thumbBtn);
      });
      const activeThumb = stripEl.querySelector('.media-lightbox-thumb.active');
      if (activeThumb && typeof activeThumb.scrollIntoView === 'function') {
        activeThumb.scrollIntoView({ block: 'nearest', inline: 'center' });
      }
    }
  }
}

export function openMediaLightbox(items, startIndex = 0, options = {}) {
  const validItems = (Array.isArray(items) ? items : []).filter((it) => it && isSafeMediaUrl(it.url));
  if (validItems.length === 0) return false;

  lightboxItems = validItems;
  lightboxIndex = Math.max(0, Math.min(startIndex, validItems.length - 1));
  lightboxOpenInApp = typeof options.openInApp === 'function' ? options.openInApp : null;

  const overlay = ensureLightboxElement();
  overlay.style.display = 'flex';
  renderActiveLightboxItem();

  if (!keydownBound && typeof document !== 'undefined' && typeof document.addEventListener === 'function') {
    document.addEventListener('keydown', handleLightboxKeydown, true);
    keydownBound = true;
  }
  return true;
}

export function openMediaLightboxFromElement(anchorEl, fallbackItem = null, openInAppFn = null) {
  const { items, startIndex } = collectMediaItemsFromScope(anchorEl, fallbackItem);
  if (items.length === 0) return false;
  return openMediaLightbox(items, startIndex, { openInApp: openInAppFn });
}

export function goToMediaLightboxIndex(index) {
  if (!lightboxEl || lightboxItems.length === 0) return;
  const clamped = Math.max(0, Math.min(index, lightboxItems.length - 1));
  if (clamped === lightboxIndex) return;
  lightboxIndex = clamped;
  renderActiveLightboxItem();
}

export function navigateMediaLightbox(delta) {
  goToMediaLightboxIndex(lightboxIndex + delta);
}

export function closeMediaLightbox() {
  pauseActiveVideo();
  if (lightboxEl) {
    lightboxEl.style.display = 'none';
    const viewportEl = lightboxEl.querySelector('[data-role="viewport"]');
    if (viewportEl) viewportEl.innerHTML = '';
  }
  lightboxItems = [];
  lightboxIndex = 0;
  lightboxOpenInApp = null;
  if (keydownBound && typeof document !== 'undefined' && typeof document.removeEventListener === 'function') {
    document.removeEventListener('keydown', handleLightboxKeydown, true);
    keydownBound = false;
  }
}

export function getMediaLightboxState() {
  return {
    isOpen: Boolean(lightboxEl && lightboxEl.style.display !== 'none'),
    items: lightboxItems.slice(),
    index: lightboxIndex
  };
}
