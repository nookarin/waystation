import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { App } from './App';
import { Appearance } from './Appearance';
import { apply, load } from './theme';
import './styles.css';

// Apply the saved colors before the first render so the page does not flash the default theme.
apply(load());

const client = new QueryClient({
  defaultOptions: { queries: { retry: false, refetchOnWindowFocus: true, staleTime: 5_000 } },
});

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={client}>
      <Appearance />
      <App />
    </QueryClientProvider>
  </StrictMode>,
);
