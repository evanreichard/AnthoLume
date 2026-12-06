import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import type { components } from '../api/schema.gen';
import { Button, Card, CardHeader } from '../Controls';
import type { Account } from '../reading';
import { session } from '../session';
import { shelfmarkKey, useShelfmarkSettings } from '../shelfmarkQueries';
import { SkeletonRows } from '../Skeleton';
import { useSnackbar } from '../Snackbar';
import { ErrorNotice } from '../ui';
import styles from '../App.module.css';
import sourceStyles from './AdminShelfmark.module.css';

type Settings = Pick<components['schemas']['ShelfmarkSettings'], 'enabled' | 'sources'>;

export function AdminShelfmark({ account }: { account: Account }) {
  const client = useQueryClient();
  const status = useShelfmarkSettings(account);
  const sources = useQuery({
    queryKey: shelfmarkKey(account, 'sources'),
    enabled: !!status.data?.configured,
    queryFn: ({ signal }) => session.api.shelfmarkSources(account, signal),
  });
  const [draft, setDraft] = useState<Settings['sources'] | undefined>(undefined);
  const { show } = useSnackbar(JSON.stringify(account));
  const save = useMutation({
    mutationFn: ({ settings }: { settings: Settings; kind: 'enabled' | 'sources' }) =>
      session.api.setShelfmarkSettings(account, settings),
    onMutate: () => client.cancelQueries({ queryKey: shelfmarkKey(account, 'settings') }),
    onSuccess: (saved, { kind }) => {
      client.setQueryData(shelfmarkKey(account, 'settings'), saved);
      if (kind === 'sources') {
        setDraft(undefined);
        void client.invalidateQueries({ queryKey: shelfmarkKey(account, 'releases') });
      }
      show({
        message:
          kind === 'sources' ? 'Sources saved.' : `Shelfmark requests ${saved.enabled ? 'enabled' : 'disabled'}.`,
      });
    },
    onError: () => client.invalidateQueries({ queryKey: shelfmarkKey(account, 'settings') }),
  });
  const current = status.data;
  const selection = draft === undefined ? current?.sources : draft;
  const available = sources.data ?? [];
  const selected = selection ?? available.map((source) => source.name);
  const names = [...new Set([...available.map((source) => source.name), ...(current?.sources ?? []), ...selected])];
  const dirty =
    draft !== undefined &&
    (selection === null || current?.sources === null
      ? selection !== current?.sources
      : selected.length !== current?.sources.length || selected.some((name) => !current?.sources?.includes(name)));
  const disabled = !current?.configured || status.isError || status.isFetching || save.isPending;

  return (
    <Card density="compact" aria-labelledby="shelfmark-heading">
      <CardHeader
        id="shelfmark-heading"
        title="Shelfmark"
        action={
          <Button
            size="slim"
            role="switch"
            aria-label="Enable Shelfmark Requests"
            aria-checked={current?.enabled ?? false}
            disabled={disabled}
            onClick={() =>
              current &&
              save.mutate({ kind: 'enabled', settings: { enabled: !current.enabled, sources: current.sources } })
            }
          >
            {save.isPending && save.variables.kind === 'enabled' ? 'Saving…' : current?.enabled ? 'On' : 'Off'}
          </Button>
        }
      />
      <ErrorNotice error={save.error ?? status.error} />
      {status.isPending && <SkeletonRows label="Checking Shelfmark settings…" count={1} />}
      {status.isError && (
        <Button size="slim" onClick={() => void status.refetch()}>
          Retry Settings Check
        </Button>
      )}
      {current && !current.configured && (
        <p className={styles.settingsCardFeedback}>
          Set <code>SHELFMARK_URL</code> and <code>SHELFMARK_API_KEY</code> on the AnthoLume server, then restart it to
          enable requests.
        </p>
      )}
      {current?.configured && (
        <div className={sourceStyles.sources}>
          <p className={styles.settingsCardFeedback}>Search selected ebook sources for EPUB releases.</p>
          {sources.isPending && <SkeletonRows label="Discovering sources…" count={1} />}
          {sources.isError && (
            <div>
              <p role="alert" className={styles.settingsCardFeedback}>
                Couldn’t discover sources. Your saved selection is preserved; you can still enable or disable requests.
              </p>
              <Button size="slim" onClick={() => void sources.refetch()} disabled={sources.isFetching}>
                {sources.isFetching ? 'Retrying…' : 'Retry Source Discovery'}
              </Button>
            </div>
          )}
          <fieldset className={sourceStyles.choices} disabled={disabled}>
            <legend>Release Sources</legend>
            <label className={sourceStyles.choice}>
              <input
                type="checkbox"
                checked={selection === null}
                onChange={(event) => setDraft(event.target.checked ? null : [])}
              />
              <span>
                Use All Enabled Sources<small>Includes sources enabled in Shelfmark later.</small>
              </span>
            </label>
            {names.map((name) => {
              const source = available.find((item) => item.name === name);
              return (
                <label key={name} className={sourceStyles.choice}>
                  <input
                    type="checkbox"
                    checked={selected.includes(name)}
                    disabled={selection === null && !sources.data}
                    onChange={(event) =>
                      setDraft(event.target.checked ? [...selected, name] : selected.filter((item) => item !== name))
                    }
                  />
                  <span>
                    {source?.display_name ?? name}
                    {!source && (
                      <small>{sources.data ? 'Unavailable in Shelfmark' : 'Saved source; availability unknown'}</small>
                    )}
                  </span>
                </label>
              );
            })}
          </fieldset>
          {sources.data?.length === 0 && (
            <p className={styles.settingsCardFeedback}>No enabled ebook sources found in Shelfmark.</p>
          )}
          {selection !== null && selected.length === 0 && (
            <p className={styles.settingsCardFeedback}>No sources selected. Release searches will return no results.</p>
          )}
          <Button
            size="slim"
            disabled={disabled || !dirty}
            onClick={() =>
              save.mutate({ kind: 'sources', settings: { enabled: current.enabled, sources: selection ?? null } })
            }
          >
            {save.isPending && save.variables.kind === 'sources' ? 'Saving Sources…' : 'Save Sources'}
          </Button>
        </div>
      )}
    </Card>
  );
}
