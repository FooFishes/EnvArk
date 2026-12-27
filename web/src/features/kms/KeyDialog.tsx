import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { CircleAlert } from 'lucide-react';
import { useEffect, useId, useState } from 'react';
import { ApiError } from '@/api/client';
import {
  createKmsKeyMutation,
  listKmsKeysQueryKey,
  listProjectsQueryKey,
} from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { errorMessage, messageFor } from '@/lib/errors';
import { Button, CancelButton, Dialog, Field, Input, NativeSelect, useToast } from '@/ui';
import styles from './Kms.module.css';
import { type Algorithm, algorithms, purposeLabels } from './labels';

const namePattern = /^[a-z0-9][a-z0-9-]{0,62}$/;

/** 新建密钥: project, name, description and algorithm. */
export function KeyDialog({
  org,
  open,
  projects,
  defaultProject,
  onOpenChange,
}: {
  org: string;
  open: boolean;
  /** Projects the caller may create keys in. */
  projects: string[];
  defaultProject?: string;
  onOpenChange: (open: boolean) => void;
}) {
  const qc = useQueryClient();
  const toast = useToast();
  const navigate = useNavigate();
  const projectId = useId();
  const [project, setProject] = useState(defaultProject ?? '');
  const [name, setName] = useState('');
  const [description, setDescription] = useState('');
  const [algorithm, setAlgorithm] = useState<Algorithm>('ecdsa-p256');
  const [submitted, setSubmitted] = useState(false);
  const create = useMutation(createKmsKeyMutation());

  useEffect(() => {
    if (!open) return;
    setProject(defaultProject ?? '');
    setName('');
    setDescription('');
    setAlgorithm('ecdsa-p256');
    setSubmitted(false);
    create.reset();
  }, [open, defaultProject, create.reset]);

  const fieldCode = (location: string) =>
    create.error instanceof ApiError
      ? create.error.fields.find((f) => f.location === location)?.code
      : undefined;
  const nameCode = fieldCode('body.name');
  const nameError =
    submitted && !namePattern.test(name.trim())
      ? messageFor('invalid_key_name')
      : nameCode
        ? messageFor(nameCode)
        : undefined;
  const formError =
    create.isError && !(create.error instanceof ApiError && create.error.fields.length > 0)
      ? errorMessage(create.error)
      : undefined;

  const submit = () => {
    setSubmitted(true);
    create.reset();
    if (!project || !namePattern.test(name.trim())) return;
    create.mutate(
      {
        path: { org, project },
        body: { name: name.trim(), description: description.trim() || undefined, algorithm },
      },
      {
        onSuccess: (k) => {
          void qc.invalidateQueries({ queryKey: listKmsKeysQueryKey({ path: { org } }).slice(0, 1) });
          void qc.invalidateQueries({ queryKey: listProjectsQueryKey({ path: { org } }) });
          toast(tr('已新建 KMS 密钥 {name}', { name: k.name }));
          onOpenChange(false);
          void navigate({
            to: '/o/$org/kms/$project/$key',
            params: { org, project: k.project, key: k.name },
          });
        },
      },
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={tr('新建 KMS 密钥')}
      width={520}
      onSubmit={submit}
      actions={
        <>
          <CancelButton onClick={() => onOpenChange(false)} />
          <Button type="submit" variant="primary" size="lg" pending={create.isPending}>
            {tr('新建')}
          </Button>
        </>
      }
    >
      {formError && (
        <p role="alert" className={styles.alert}>
          <CircleAlert size={15} strokeWidth={2.2} aria-hidden />
          {formError}
        </p>
      )}
      <div className={styles.fieldRow}>
        <label className={styles.label} htmlFor={projectId}>
          {tr('项目')}
        </label>
        <NativeSelect
          id={projectId}
          value={project}
          onChange={(e) => {
            setProject(e.target.value);
            create.reset();
          }}
        >
          {projects.map((p) => (
            <option key={p} value={p}>
              {p}
            </option>
          ))}
        </NativeSelect>
      </div>
      <Field
        label={tr('名称')}
        hint={tr('小写字母、数字与连字符（-），例如 android-release')}
        error={nameError}
      >
        {({ id, describedBy, invalid }) => (
          <Input
            id={id}
            size="lg"
            mono
            autoComplete="off"
            value={name}
            invalid={invalid}
            aria-describedby={describedBy}
            onChange={(e) => {
              setName(e.target.value);
              create.reset();
            }}
          />
        )}
      </Field>
      <Field label={tr('说明')} error={undefined}>
        {({ id, describedBy }) => (
          <Input
            id={id}
            size="lg"
            autoComplete="off"
            value={description}
            aria-describedby={describedBy}
            onChange={(e) => setDescription(e.target.value)}
          />
        )}
      </Field>
      {(['sign', 'encrypt'] as const).map((purpose) => (
        <fieldset key={purpose} className={styles.kinds}>
          <legend className={styles.kindLegend}>{purposeLabels[purpose]}</legend>
          <div className={styles.kindOptions}>
            {algorithms
              .filter((a) => a.purpose === purpose)
              .map((a) => (
                <label key={a.id} className={styles.kind}>
                  <input
                    type="radio"
                    name="algorithm"
                    value={a.id}
                    checked={algorithm === a.id}
                    onChange={() => setAlgorithm(a.id)}
                  />
                  {a.label}
                </label>
              ))}
          </div>
        </fieldset>
      ))}
    </Dialog>
  );
}
