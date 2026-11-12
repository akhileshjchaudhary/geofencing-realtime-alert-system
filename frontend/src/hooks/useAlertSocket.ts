import { useEffect, useRef, useState } from 'react';
import { alertSocketProtocols, alertSocketUrl } from '../api/client';
import type { AlertMessage } from '../api/types';

export type SocketStatus = 'connecting' | 'open' | 'reconnecting';

const BASE_DELAY_MS = 1_000;
const MAX_DELAY_MS = 30_000;

interface Handlers {
  onAlert: (alert: AlertMessage) => void;
  /** Called after a dropped connection is restored, with the time it was lost. */
  onReconnected: (lostAt: string) => void;
}

/** Keeps one WebSocket open for the life of the component, reconnecting with backoff. */
export function useAlertSocket(handlers: Handlers): SocketStatus {
  const [status, setStatus] = useState<SocketStatus>('connecting');

  // A ref lets the socket always call the latest handlers without reconnecting.
  const latest = useRef(handlers);
  useEffect(() => {
    latest.current = handlers;
  });

  useEffect(() => {
    let socket: WebSocket;
    let retryTimer: ReturnType<typeof setTimeout>;
    let attempts = 0;
    let lostAt: string | null = null;
    let stopped = false;

    function connect() {
      socket = new WebSocket(alertSocketUrl(), alertSocketProtocols());

      socket.onopen = () => {
        attempts = 0;
        setStatus('open');
        if (lostAt) {
          latest.current.onReconnected(lostAt);
          lostAt = null;
        }
      };

      socket.onmessage = (event) => {
        try {
          latest.current.onAlert(JSON.parse(event.data) as AlertMessage);
        } catch {
          console.error('Ignored a malformed alert message');
        }
      };

      socket.onclose = () => {
        if (stopped) return;
        lostAt ??= new Date().toISOString();
        setStatus('reconnecting');
        // Jitter stops every open tab reconnecting at the same moment.
        const ceiling = Math.min(MAX_DELAY_MS, BASE_DELAY_MS * 2 ** attempts);
        attempts += 1;
        retryTimer = setTimeout(connect, ceiling / 2 + Math.random() * (ceiling / 2));
      };
    }

    connect();
    return () => {
      stopped = true;
      clearTimeout(retryTimer);
      socket.close();
    };
  }, []);

  return status;
}
