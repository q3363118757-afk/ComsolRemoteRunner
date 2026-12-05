import React from 'react';
import { createRoot } from 'react-dom/client';
import './style.css';
import App from './App';

class ErrorBoundary extends React.Component<
  { children: React.ReactNode },
  { hasError: boolean; message: string }
> {
  constructor(props: { children: React.ReactNode }) {
    super(props);
    this.state = { hasError: false, message: '' };
  }

  static getDerivedStateFromError(error: Error) {
    return { hasError: true, message: error?.message || String(error) };
  }

  render() {
    if (this.state.hasError) {
      return (
        <div
          style={{
            height: '100vh',
            display: 'flex',
            flexDirection: 'column',
            alignItems: 'center',
            justifyContent: 'center',
            padding: 32,
            textAlign: 'center',
            background: 'var(--bg-canvas)',
            color: 'var(--text-primary)',
          }}
        >
          <h2 style={{ margin: '0 0 8px', fontSize: 18 }}>界面渲染出现异常</h2>
          <p style={{ margin: '0 0 18px', color: 'var(--text-muted)', maxWidth: 460 }}>
            {this.state.message}
          </p>
          <button
            type="button"
            className="btn btn-primary"
            onClick={() => this.setState({ hasError: false, message: '' })}
          >
            恢复界面
          </button>
        </div>
      );
    }
    return this.props.children;
  }
}

const container = document.getElementById('root');
const root = createRoot(container!);

root.render(
  <React.StrictMode>
    <ErrorBoundary>
      <App />
    </ErrorBoundary>
  </React.StrictMode>,
);
