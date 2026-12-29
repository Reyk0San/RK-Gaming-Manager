import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { nintendo, type Item, type Choice, type Store } from '@/api/nintendo';

export const selectClass =
  'min-h-11 w-full min-w-0 rounded-md border border-input bg-background px-3 text-base';

function Search({ item, choose }: { item: Item; choose: (id: number) => void }) {
  const [text, setText] = useState(item.title);
  const [search, setSearch] = useState('');
  const hits = useQuery({
    queryKey: ['nintendo-candidates', item.platform, search],
    queryFn: ({ signal }) => nintendo.search(item.platform, search, signal),
    enabled: !!search,
    retry: false,
  });
  const games = hits.data ?? [];
  return (
    <div className="space-y-2">
      <form
        className="flex flex-wrap gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          if (!text.trim()) return;
          if (search === text.trim()) void hits.refetch();
          else setSearch(text.trim());
        }}
      >
        <Input
          className="min-w-0 flex-1 basis-44 text-base"
          aria-label="IGDB title"
          value={text}
          onChange={(e) => {
            setText(e.target.value);
            setSearch('');
          }}
        />
        <Button variant="outline" type="submit" disabled={!text.trim() || hits.isFetching}>
          {hits.isFetching ? 'Searching…' : 'Search IGDB'}
        </Button>
      </form>
      {hits.isError && (
        <p role="alert">{hits.error.message}. You can still import activity only.</p>
      )}
      {hits.isSuccess && !games.length && <p>No compatible games found. Try another title.</p>}
      {games.length > 1 && (
        <p role="status">Multiple matches. Check the edition and year before choosing.</p>
      )}
      {games.map((g) => (
        <div key={g.IgdbID} className="flex flex-wrap items-center gap-3 rounded-md border p-3">
          {g.CoverArtURL?.startsWith('https://images.igdb.com/') && (
            <img className="w-10 rounded" alt="" src={g.CoverArtURL} />
          )}
          <div className="min-w-0 flex-1 basis-40">
            <strong>{g.Title}</strong> {g.ReleaseDate?.slice(0, 4)}
            <p>{g.PlatformNames?.join(', ')}</p>
            <a
              className="underline"
              href={
                'https://www.igdb.com/games/' + encodeURIComponent(g.IgdbSlug || String(g.IgdbID))
              }
              target="_blank"
              rel="noreferrer"
            >
              IGDB #{g.IgdbID}
            </a>
          </div>
          <Button
            type="button"
            aria-label={'Choose IGDB ' + g.IgdbID}
            onClick={() => choose(g.IgdbID)}
          >
            Choose
          </Button>
        </div>
      ))}
    </div>
  );
}

export function Match({
  item,
  saved,
  choice,
  change,
}: {
  item: Item;
  saved?: number;
  choice: Choice;
  change: (choice: Choice) => void;
}) {
  const [editing, setEditing] = useState(false);
  const id = saved ?? choice.igdb_id;
  return (
    <div className="space-y-3 border-t pt-3 text-sm">
      {id && (
        <div className="flex flex-wrap items-center gap-2">
          <strong>IGDB #{id}</strong>
          {saved ? (
            <span>Saved match</span>
          ) : (
            <>
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={() => setEditing(!editing)}
              >
                Change match
              </Button>
              <Button
                type="button"
                size="sm"
                variant="ghost"
                onClick={() => {
                  change({ include: true });
                  setEditing(false);
                }}
              >
                Clear
              </Button>
            </>
          )}
        </div>
      )}
      {!saved && (!id || editing) && (
        <Search
          item={item}
          choose={(igdb_id) => {
            change({ include: true, igdb_id });
            setEditing(false);
          }}
        />
      )}
      {item.platform_id ? (
        <p>Already linked to your collection</p>
      ) : id ? (
        <>
          <label className="flex min-h-11 items-center gap-2">
            <input
              className="size-5"
              type="checkbox"
              checked={!!choice.storefront}
              onChange={(e) =>
                change({
                  include: true,
                  igdb_id: id,
                  storefront: e.target.checked ? 'physical' : undefined,
                })
              }
            />
            I own this game · Add or link a copy
          </label>
          {choice.storefront && (
            <label className="block">
              Copy type
              <select
                className={selectClass}
                value={choice.storefront}
                onChange={(e) => change({ ...choice, storefront: e.target.value as Store })}
              >
                <option value="physical">Physical</option>
                {item.platform !== 'nintendo-3ds' && (
                  <option value="nintendo-eshop">Nintendo eShop</option>
                )}
              </select>
            </label>
          )}
        </>
      ) : (
        <p className="text-muted-foreground">
          Activity only. Choose a match to link a library copy.
        </p>
      )}
    </div>
  );
}
