import * as React from 'react';
import { useEditor, EditorContent } from '@tiptap/react';
import type { Node as ProseMirrorNode } from '@tiptap/pm/model';
import { isNoteLink, sanitizePersonalNotes } from '@/lib/sanitize-personal-notes';
import StarterKit from '@tiptap/starter-kit';
import Placeholder from '@tiptap/extension-placeholder';
import { cn } from '@/lib/utils';
import { Button } from './button';
import {
  Bold,
  Italic,
  Strikethrough,
  List,
  ListOrdered,
  Heading1,
  Heading2,
  Heading3,
  Pilcrow,
} from 'lucide-react';

export interface NotesEditorProps {
  value?: string;
  onChange?: (value: string, changed: boolean) => void;
  placeholder?: string;
  editable?: boolean;
  className?: string;
}

const notesKit = StarterKit.configure({
  heading: { levels: [1, 2, 3] },
  link: { isAllowedUri: (url, { defaultValidate }) => defaultValidate(url) && isNoteLink(url) },
});

export function NotesEditor({
  value = '',
  onChange,
  placeholder = 'Write something...',
  editable = true,
  className,
}: NotesEditorProps) {
  const safeValue = React.useMemo(() => sanitizePersonalNotes(value), [value]);
  const lastValue = React.useRef(value);
  const original = React.useRef<{ doc: ProseMirrorNode; value: string } | null>(null);
  const editor = useEditor({
    extensions: [
      notesKit,
      Placeholder.configure({
        placeholder,
      }),
    ],
    content: safeValue,
    editable,
    immediatelyRender: false,
    editorProps: {
      transformPastedHTML: sanitizePersonalNotes,
      attributes: {
        class: cn(
          'prose prose-sm dark:prose-invert max-w-none focus:outline-none min-h-[150px] p-3',
          'prose-headings:mb-2 prose-headings:mt-4 prose-p:my-2 prose-ul:my-2 prose-ol:my-2',
        ),
      },
    },
    onUpdate: ({ editor, transaction }) => {
      if (!transaction.docChanged) return;
      original.current ??= { doc: transaction.before, value: lastValue.current };
      const html = editor.isEmpty ? '' : sanitizePersonalNotes(editor.getHTML());
      const changed = !original.current.doc.eq(editor.state.doc);
      // Undo restores the original prop, even when its raw HTML differs from the safe DOM.
      lastValue.current = changed ? html : original.current.value;
      onChange?.(html, changed);
    },
  });

  // Sync content when value prop changes externally
  React.useEffect(() => {
    // Ignore the parent echo of our own edit to preserve selection and undo.
    if (!editor || value === lastValue.current) return;
    lastValue.current = value;
    editor.commands.setContent(safeValue, { emitUpdate: false });
    original.current = { doc: editor.state.doc, value };
  }, [editor, value, safeValue]);

  // Update editable state
  React.useEffect(() => {
    if (editor && editor.isEditable !== editable) {
      editor.setEditable(editable, false);
    }
  }, [editor, editable]);

  if (!editor) {
    return null;
  }

  return (
    <div className={cn('rounded-md border bg-background', className)}>
      {editable && (
        <div className="flex flex-wrap items-center gap-1 border-b bg-muted/50 p-2">
          {/* Text formatting */}
          <div className="flex items-center gap-0.5">
            <ToolbarButton
              onClick={() => editor.chain().focus().toggleBold().run()}
              active={editor.isActive('bold')}
              title="Bold (Ctrl+B)"
            >
              <Bold className="h-4 w-4" />
            </ToolbarButton>
            <ToolbarButton
              onClick={() => editor.chain().focus().toggleItalic().run()}
              active={editor.isActive('italic')}
              title="Italic (Ctrl+I)"
            >
              <Italic className="h-4 w-4" />
            </ToolbarButton>
            <ToolbarButton
              onClick={() => editor.chain().focus().toggleStrike().run()}
              active={editor.isActive('strike')}
              title="Strikethrough"
            >
              <Strikethrough className="h-4 w-4" />
            </ToolbarButton>
          </div>

          <div className="h-6 w-px bg-border mx-1" />

          {/* Headings */}
          <div className="flex items-center gap-0.5">
            <ToolbarButton
              onClick={() => editor.chain().focus().setParagraph().run()}
              active={!editor.isActive('heading')}
              title="Paragraph"
            >
              <Pilcrow className="h-4 w-4" />
            </ToolbarButton>
            <ToolbarButton
              onClick={() => editor.chain().focus().toggleHeading({ level: 1 }).run()}
              active={editor.isActive('heading', { level: 1 })}
              title="Heading 1"
            >
              <Heading1 className="h-4 w-4" />
            </ToolbarButton>
            <ToolbarButton
              onClick={() => editor.chain().focus().toggleHeading({ level: 2 }).run()}
              active={editor.isActive('heading', { level: 2 })}
              title="Heading 2"
            >
              <Heading2 className="h-4 w-4" />
            </ToolbarButton>
            <ToolbarButton
              onClick={() => editor.chain().focus().toggleHeading({ level: 3 }).run()}
              active={editor.isActive('heading', { level: 3 })}
              title="Heading 3"
            >
              <Heading3 className="h-4 w-4" />
            </ToolbarButton>
          </div>

          <div className="h-6 w-px bg-border mx-1" />

          {/* Lists */}
          <div className="flex items-center gap-0.5">
            <ToolbarButton
              onClick={() => editor.chain().focus().toggleBulletList().run()}
              active={editor.isActive('bulletList')}
              title="Bullet list"
            >
              <List className="h-4 w-4" />
            </ToolbarButton>
            <ToolbarButton
              onClick={() => editor.chain().focus().toggleOrderedList().run()}
              active={editor.isActive('orderedList')}
              title="Numbered list"
            >
              <ListOrdered className="h-4 w-4" />
            </ToolbarButton>
          </div>
        </div>
      )}

      <EditorContent editor={editor} />
    </div>
  );
}

interface ToolbarButtonProps {
  onClick: () => void;
  active?: boolean;
  title: string;
  children: React.ReactNode;
}

function ToolbarButton({ onClick, active, title, children }: ToolbarButtonProps) {
  return (
    <Button
      type="button"
      variant={active ? 'default' : 'ghost'}
      size="sm"
      onClick={onClick}
      title={title}
      aria-label={title}
      className={cn('h-8 w-8 p-0', active && 'bg-primary text-primary-foreground')}
    >
      {children}
    </Button>
  );
}

// Read-only viewer for displaying rich text content
export function NotesViewer({ content, className }: { content: string; className?: string }) {
  const safeContent = React.useMemo(() => sanitizePersonalNotes(content), [content]);
  const editor = useEditor({
    extensions: [notesKit],
    content: safeContent,
    editable: false,
    immediatelyRender: false,
    editorProps: {
      transformPastedHTML: sanitizePersonalNotes,
      attributes: {
        class: cn(
          'prose prose-sm dark:prose-invert max-w-none',
          'prose-headings:mb-2 prose-headings:mt-4 prose-p:my-2 prose-ul:my-2 prose-ol:my-2',
        ),
      },
    },
  });

  // Sync content when it changes
  React.useEffect(() => {
    if (editor && safeContent !== editor.getHTML()) {
      editor.commands.setContent(safeContent, { emitUpdate: false });
    }
  }, [editor, safeContent]);

  if (!editor) {
    return null;
  }

  return (
    <div className={className}>
      <EditorContent editor={editor} />
    </div>
  );
}
