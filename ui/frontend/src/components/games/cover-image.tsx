import { useState, type ReactNode } from 'react';

export function CoverImage({
  src,
  alt,
  className,
  children,
}: {
  src?: string | null;
  alt: string;
  className?: string;
  children: ReactNode;
}) {
  const [failed, setFailed] = useState<string>();
  if (!src || failed === src) return children;
  return (
    <img
      src={src}
      alt={alt}
      loading="lazy"
      className={className}
      style={{ width: '100%', height: '100%', objectFit: 'cover' }}
      onError={() => setFailed(src)}
    />
  );
}
