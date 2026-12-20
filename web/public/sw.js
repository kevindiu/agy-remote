self.addEventListener('install', () => {
  self.skipWaiting();
});

self.addEventListener('activate', (event) => {
  event.waitUntil(self.clients.claim());
});

self.addEventListener('push', (event) => {
  let data = { title: 'AGY Remote', body: 'New update', sessionId: '', tag: 'agy-remote' };
  try {
    if (event.data) {
      data = { ...data, ...event.data.json() };
    }
  } catch {
    if (event.data) {
      data.body = event.data.text();
    }
  }

  const options = {
    body: data.body,
    tag: data.tag || (data.sessionId ? `session-${data.sessionId}` : 'agy-remote'),
    icon: '/icon.svg',
    badge: '/icon.svg',
    data: { sessionId: data.sessionId || '' },
    renotify: Boolean(data.urgent),
  };

  event.waitUntil(self.registration.showNotification(data.title || 'AGY Remote', options));
});

self.addEventListener('notificationclick', (event) => {
  event.notification.close();
  const sessionId = event.notification.data?.sessionId;
  const targetUrl = sessionId ? `/?session=${encodeURIComponent(sessionId)}` : '/';

  event.waitUntil(
    self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then((clients) => {
      for (const client of clients) {
        if ('focus' in client) {
          client.postMessage({ type: 'open_session', sessionId });
          return client.focus();
        }
      }
      if (self.clients.openWindow) {
        return self.clients.openWindow(targetUrl);
      }
      return undefined;
    })
  );
});
