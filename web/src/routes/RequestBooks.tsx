import { useEffect, useState } from 'react';
import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { Navigate } from 'react-router';
import { ActionRow, ActionRows, Button, Card, CardHeader, SearchField, SegmentedControl } from '../Controls';
import type { ShelfmarkBook } from '../api/shelfmark';
import type { Account } from '../reading';
import { session, useSession } from '../session';
import { ShelfmarkReleaseDialog, ShelfmarkCover, bookByline, bookKey } from '../ShelfmarkReleaseDialog';
import { shelfmarkKey, useShelfmarkSettings } from '../shelfmarkQueries';
import { ErrorNotice, PageHeader } from '../ui';
import styles from '../App.module.css';
import coverStyles from '../Shelfmark.module.css';

const historyPageSize = 50;
const requestCount = (count: number) => `${count} ${count === 1 ? 'request' : 'requests'}`;

export function RequestBooks() {
  const { access } = useSession();
  const account = access.kind === 'authenticated' ? access.account : undefined;
  const status = useShelfmarkSettings(account);
  if (!account || (!status.isError && status.data && !status.data.enabled)) return <Navigate to="/library" replace />;
  if (status.isError || !status.data)
    return (
      <>
        <PageHeader title="Request" mobileBrand />
        {status.isError ? (
          <>
            <ErrorNotice error={status.error} />
            <Button size="slim" disabled={status.isFetching} onClick={() => void status.refetch()}>
              Retry Settings Check
            </Button>
          </>
        ) : (
          <p role="status">Checking Shelfmark settings…</p>
        )}
      </>
    );
  return <RequestCatalog key={JSON.stringify(account)} account={account} />;
}

function RequestCatalog({ account }: { account: Account }) {
  const [desktop, setDesktop] = useState(() => window.matchMedia('(min-width: 900px)').matches);
  useEffect(() => {
    const media = window.matchMedia('(min-width: 900px)');
    const update = () => setDesktop(media.matches);
    media.addEventListener('change', update);
    return () => media.removeEventListener('change', update);
  }, []);
  const [view, setView] = useState<'search' | 'history'>('search');
  const showSearch = desktop || view === 'search';
  const showHistory = desktop || view === 'history';
  const [query, setQuery] = useState('');
  const [term, setTerm] = useState('');
  const [selected, select] = useState<{ book: ShelfmarkBook; history: boolean } | null>(null);
  const searchKey = shelfmarkKey(account, 'search');
  const historyKey = shelfmarkKey(account, 'history');
  const search = useQuery({
    queryKey: [...searchKey, term],
    enabled: showSearch && !!term,
    queryFn: ({ signal }) => session.api.shelfmarkSearch(account, term, signal),
  });
  const history = useInfiniteQuery({
    queryKey: historyKey,
    enabled: showHistory,
    initialPageParam: 0,
    queryFn: ({ pageParam, signal }) => session.api.shelfmarkHistory(account, pageParam, signal),
    getNextPageParam: (page, _pages, offset) => (page.length > historyPageSize ? offset + historyPageSize : undefined),
  });
  const historyRows = history.data?.pages.flatMap((page) => page.slice(0, historyPageSize)) ?? [];
  const results = search.data ?? [];
  function editQuery(value: string) {
    setQuery(value);
    if (value.trim() !== term) setTerm('');
  }
  return (
    <>
      <PageHeader title="Request" mobileBrand />
      <div className={styles.settingsLayout}>
        {!desktop && (
          <SegmentedControl
            label="Request Views"
            options={[
              ['search', 'Search'],
              ['history', 'History'],
            ]}
            value={view}
            onChange={setView}
          />
        )}
        {showSearch && (
          <Card density="compact" aria-labelledby="request-search">
            <CardHeader id="request-search" title="Find a Book" />
            <form
              role="search"
              className={styles.settingsCardRows}
              onSubmit={(event) => {
                event.preventDefault();
                const next = query.trim();
                if (next && next === term) void search.refetch();
                else setTerm(next);
              }}
            >
              <SearchField
                aria-label="Search Books to Request"
                placeholder="Search by title or author"
                value={query}
                enterKeyHint="search"
                maxLength={128}
                submit={{ label: 'Search Books', title: 'Search Books' }}
                onChange={(event) => editQuery(event.target.value)}
                onClear={query ? () => editQuery('') : undefined}
              />
            </form>
            {term && (
              <div role="group" aria-label="Search Results" className={coverStyles.results}>
                {search.isFetching && (
                  <p className={results.length ? styles.srOnly : coverStyles.resultStatus} role="status">
                    {!results.length && <span className={styles.lookupSpinner} aria-hidden="true" />}
                    <span>Searching Shelfmark for books…</span>
                  </p>
                )}
                {search.isError && (
                  <>
                    <ErrorNotice error={search.error} />
                    <Button size="slim" onClick={() => void search.refetch()}>
                      Retry Search
                    </Button>
                  </>
                )}
                {!search.isError && !search.isFetching && search.data && (
                  <p className={results.length ? styles.srOnly : coverStyles.resultStatus} role="status">
                    {results.length
                      ? `${results.length} ${results.length === 1 ? 'book' : 'books'} found`
                      : 'No books found. Try another title or author.'}
                  </p>
                )}
                {results.length > 0 && (
                  <ActionRows className={coverStyles.bookRows}>
                    {results.map((book) => (
                      <ActionRow
                        key={bookKey(book)}
                        leading={<ShelfmarkCover account={account} book={book} />}
                        label={book.title}
                        subtitle={bookByline(book, book.request_count ? requestCount(book.request_count) : '')}
                        onClick={() => select({ book, history: false })}
                      />
                    ))}
                  </ActionRows>
                )}
              </div>
            )}
          </Card>
        )}
        {showHistory && (
          <Card density="compact" aria-labelledby="request-history">
            <CardHeader id="request-history" title="Request History" />
            <ErrorNotice error={history.error} />
            {history.isPending && (
              <p className={styles.settingsCardFeedback} role="status">
                Loading request history…
              </p>
            )}
            {history.isSuccess && !historyRows.length && (
              <p className={coverStyles.resultStatus}>No books requested yet.</p>
            )}
            {historyRows.length > 0 && (
              <ActionRows className={coverStyles.bookRows}>
                {historyRows.map((book) => (
                  <ActionRow
                    key={bookKey(book)}
                    leading={<ShelfmarkCover account={account} book={book} />}
                    label={book.title}
                    subtitle={bookByline(book, requestCount(book.request_count))}
                    onClick={() => select({ book, history: true })}
                  />
                ))}
              </ActionRows>
            )}
            {(history.hasNextPage || history.isError) && (
              <Button
                size="slim"
                disabled={history.isFetching}
                onClick={() =>
                  void (history.isFetchNextPageError || !history.isError ? history.fetchNextPage() : history.refetch())
                }
              >
                {history.isFetching ? 'Loading Requests…' : history.isError ? 'Retry History' : 'Load More Requests'}
              </Button>
            )}
          </Card>
        )}
      </div>
      {selected && (
        <ShelfmarkReleaseDialog
          account={account}
          book={selected.book}
          history={selected.history}
          onClose={() => select(null)}
        />
      )}
    </>
  );
}
