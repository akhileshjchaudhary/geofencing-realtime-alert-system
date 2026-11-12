import { useEffect, useState, type FormEvent } from 'react';
import App from '../App';
import { ApiError, api, clearAccessToken, errorMessage, getAccessToken, getAccountEmail, saveAccessToken } from '../api/client';
import { Field, FormError } from './common';

type AuthMode = 'login' | 'register';

export function AuthGate() {
  const [token, setToken] = useState(() => getAccessToken());
  const [email, setEmail] = useState(() => getAccountEmail());
  const [restoring, setRestoring] = useState(true);
  // The backend says whether it needs a token. Until that is known, assume it does.
  const [authRequired, setAuthRequired] = useState(true);

  useEffect(() => {
    let active = true;
    // The two requests are independent, so they run at the same time. If the
    // health check fails, the sign-in form explains the problem on submit.
    const checkAuthRequired = api
      .health()
      .then((health) => health.auth_required !== false)
      .catch(() => true);
    const restoreSession = api
      .refresh()
      .then((result) => {
        if (!active) return;
        saveAccessToken(result.access_token, result.email);
        setToken(result.access_token);
        setEmail(result.email);
      })
      .catch((cause: unknown) => {
        if (!active) return;
        if (cause instanceof ApiError && cause.status === 401) clearAccessToken();
        setToken(getAccessToken());
        setEmail(getAccountEmail());
      });
    void Promise.all([checkAuthRequired, restoreSession]).then(([required]) => {
      if (!active) return;
      if (!required) {
        // Everyone shares one workspace, so a personal session is not used.
        clearAccessToken();
        setToken(null);
        setEmail('');
      }
      setAuthRequired(required);
      setRestoring(false);
    });
    return () => {
      active = false;
    };
  }, []);

  useEffect(() => {
    function handleExpired() {
      clearAccessToken();
      setToken(null);
      setEmail('');
    }
    window.addEventListener('auth:expired', handleExpired);
    return () => window.removeEventListener('auth:expired', handleExpired);
  }, []);

  useEffect(() => {
    if (!token) return;
    const timer = window.setInterval(() => {
      void api.refresh().then((result) => {
        saveAccessToken(result.access_token, result.email);
        setToken(result.access_token);
        setEmail(result.email);
      }).catch((cause: unknown) => {
        if (cause instanceof ApiError && cause.status === 401) {
          clearAccessToken();
          setToken(null);
          setEmail('');
          window.dispatchEvent(new Event('auth:expired'));
          return;
        }
        console.error('Unable to refresh the login session', cause);
      });
    }, 12 * 60 * 1000);
    return () => window.clearInterval(timer);
  }, [token]);

  function logout() {
    void api.logout().catch((cause: unknown) => {
      console.error('Unable to revoke the login session', cause);
    });
    clearAccessToken();
    setToken(null);
    setEmail('');
  }

  if (restoring) {
    return <main className="auth-page"><p role="status">Restoring your session…</p></main>;
  }
  if (!authRequired) return <App accountEmail={null} onLogout={null} />;
  if (token) return <App accountEmail={email} onLogout={logout} />;
  return (
    <AuthScreen
      onAuthenticated={(nextToken, accountEmail) => {
        saveAccessToken(nextToken, accountEmail);
        setToken(nextToken);
        setEmail(accountEmail);
      }}
    />
  );
}

function AuthScreen({ onAuthenticated }: { onAuthenticated: (token: string, email: string) => void }) {
  const [mode, setMode] = useState<AuthMode>('login');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [submitting, setSubmitting] = useState(false);

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    setError(null);
    setSubmitting(true);
    try {
      const result = mode === 'login'
        ? await api.login(email, password)
        : await api.register(email, password);
      onAuthenticated(result.access_token, result.email);
    } catch (cause) {
      setError(errorMessage(cause));
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <main className="auth-page">
      <form className="card auth-card" onSubmit={(event) => void submit(event)}>
        <div className="brand auth-brand">
          <span className="brand__mark" aria-hidden="true" />
          Fenceline
        </div>
        <h1>{mode === 'login' ? 'Sign in to your account' : 'Create your account'}</h1>
        <p className="auth-description">Sign in to manage geofences, vehicles, and live alerts.</p>

        <Field label="Email">
          <input
            type="email"
            autoComplete="email"
            required
            maxLength={254}
            value={email}
            onChange={(event) => setEmail(event.target.value)}
          />
        </Field>
        <Field label="Password" hint={mode === 'register' ? 'Use at least 8 characters.' : undefined}>
          <input
            type="password"
            autoComplete={mode === 'login' ? 'current-password' : 'new-password'}
            required
            minLength={8}
            maxLength={72}
            value={password}
            onChange={(event) => setPassword(event.target.value)}
          />
        </Field>

        <FormError message={error} />
        <button className="button button--primary" type="submit" disabled={submitting}>
          {submitting ? 'Please wait…' : mode === 'login' ? 'Sign in' : 'Create account'}
        </button>
        <p className="auth-switch">
          {mode === 'login' ? 'New here?' : 'Already have an account?'}{' '}
          <button
            className="auth-link"
            type="button"
            onClick={() => {
              setMode(mode === 'login' ? 'register' : 'login');
              setError(null);
            }}
          >
            {mode === 'login' ? 'Create an account' : 'Sign in'}
          </button>
        </p>
      </form>
    </main>
  );
}
