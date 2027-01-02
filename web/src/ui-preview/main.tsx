import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import '../styles/globals.css';
import { LibraryPreview } from './LibraryPreview';

const params = new URLSearchParams(location.search);
document.documentElement.classList.toggle('dark', params.get('theme') === 'dark');
if (params.get('density') === 'compact') document.documentElement.dataset.density = 'compact';

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <LibraryPreview />
  </StrictMode>
);
