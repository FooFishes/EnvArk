import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DropZone } from './DropZone';

afterEach(() => cleanup());

const file = new File(['x'], 'a.pem');
const dragged = { dataTransfer: { types: ['Files'], files: [file] } };

describe('drop zones', () => {
  it('hands the file to the zone it is let go over, and to no other', () => {
    const cert = vi.fn();
    const key = vi.fn();
    render(
      <>
        <DropZone hint="证书" onFile={cert} />
        <DropZone slim hint="私钥" onFile={key} />
      </>,
    );
    const target = screen.getByText('私钥');
    fireEvent.dragOver(target, dragged);
    expect(document.querySelectorAll('[data-drag="over"]')).toHaveLength(1);
    expect(document.querySelectorAll('[data-drag="near"]')).toHaveLength(1);
    fireEvent.drop(document.querySelector('[data-drag="over"]') as Element, dragged);
    expect(key).toHaveBeenCalledWith(file);
    expect(cert).not.toHaveBeenCalled();
    expect(document.querySelector('[data-drag]')).toBeNull();
  });

  it('keeps the page when a file is let go beside the zone, and leaves zones behind a dialog alone', () => {
    const onFile = vi.fn();
    render(
      <>
        <p>beside</p>
        <div aria-hidden="true">
          <DropZone hint="behind" onFile={onFile} />
        </div>
      </>,
    );
    fireEvent.dragOver(screen.getByText('beside'), dragged);
    expect(document.querySelector('[data-drag]')).toBeNull();
    // fireEvent returns false when the default, leaving the page, was prevented.
    expect(fireEvent.drop(screen.getByText('beside'), dragged)).toBe(false);
    fireEvent.drop(screen.getByText('behind'), dragged);
    expect(onFile).not.toHaveBeenCalled();
  });
});
