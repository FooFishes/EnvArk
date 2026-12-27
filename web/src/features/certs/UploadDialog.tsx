import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useId, useState } from 'react';
import { createCertificateMutation } from '@/api/gen/@tanstack/react-query.gen';
import { tr } from '@/i18n';
import { Button, CancelButton, Dialog, Field, Input, NativeSelect, useToast } from '@/ui';
import { invalidateCerts } from './access';
import styles from './Certs.module.css';
import { certFieldError } from './errors';
import { type CertCategory, categories, categoryLabels } from './labels';
import { nameFromFile, ParseResult, UploadFields, uploadErrors, useUpload } from './UploadFields';

const namePattern = /^[a-z0-9][a-z0-9-]{0,62}$/;

interface Props {
  org: string;
  open: boolean;
  /** Projects the caller may upload to. */
  projects: string[];
  defaultProject?: string;
  onOpenChange: (open: boolean) => void;
  onCreated: (project: string, name: string) => void;
}

/** 上传证书: a project, a file and its passwords, a name and a category, then 保存. */
export function UploadDialog(props: Props) {
  // Mounted only while open, so every opening starts empty.
  return props.open ? <UploadForm {...props} /> : null;
}

function UploadForm({ org, open, projects, defaultProject, onOpenChange, onCreated }: Props) {
  const qc = useQueryClient();
  const toast = useToast();
  const selectId = useId();
  const projectId = useId();
  const [project, setProject] = useState(defaultProject ?? projects[0] ?? '');
  const upload = useUpload(org, project);
  const [name, setName] = useState<string | null>(null);
  const [category, setCategory] = useState<CertCategory | null>(null);
  const create = useMutation({
    ...createCertificateMutation(),
    onSuccess: async (data) => {
      await invalidateCerts(qc, org);
      toast(tr('已上传证书 {name}', { name: data.certificate.name }));
      onOpenChange(false);
      onCreated(data.certificate.project, data.certificate.name);
    },
  });

  const result = upload.result;
  const shownName = name ?? (upload.file ? nameFromFile(upload.file.name) : '');
  const shownCategory = category ?? result?.suggested_category ?? 'web';
  const nameProblem =
    shownName && !namePattern.test(shownName)
      ? tr('仅限小写字母、数字与连字符（-），最长 63 位')
      : certFieldError(create.error, 'body.name');
  const errors = uploadErrors(upload, create.error);
  const ready = Boolean(upload.body && result && shownName && !nameProblem);

  const submit = () => {
    if (!ready || !upload.body) return;
    create.mutate({
      path: { org, project },
      body: { ...upload.body, name: shownName, category: shownCategory },
    });
  };

  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={tr('上传证书')}
      width={600}
      onSubmit={submit}
      summary={errors.form && <span className={styles.error}>{errors.form}</span>}
      actions={
        <>
          <CancelButton onClick={() => onOpenChange(false)} />
          <Button type="submit" variant="primary" size="lg" disabled={!ready} pending={create.isPending}>
            {tr('保存')}
          </Button>
        </>
      }
    >
      <div className={styles.form}>
        <div className={styles.section}>
          <label className={styles.label} htmlFor={projectId}>
            {tr('项目')}
          </label>
          <NativeSelect
            id={projectId}
            value={project}
            onChange={(e) => {
              create.reset();
              setProject(e.target.value);
            }}
          >
            {projects.map((p) => (
              <option key={p} value={p}>
                {p}
              </option>
            ))}
          </NativeSelect>
        </div>
        <UploadFields upload={upload} submitError={create.error} />
        {upload.file && (
          <div className={styles.pair}>
            <Field label={tr('名称')} hint={tr('仅限小写字母、数字与连字符（-）')} error={nameProblem}>
              {({ id, describedBy, invalid }) => (
                <Input
                  id={id}
                  size="lg"
                  mono
                  autoComplete="off"
                  value={shownName}
                  invalid={invalid}
                  aria-describedby={describedBy}
                  onChange={(e) => {
                    create.reset();
                    setName(e.target.value);
                  }}
                />
              )}
            </Field>
            <div className={styles.section}>
              <label className={styles.label} htmlFor={selectId}>
                {tr('证书类别')}
              </label>
              <NativeSelect
                id={selectId}
                value={shownCategory}
                onChange={(e) => setCategory(e.target.value as CertCategory)}
              >
                {categories.map((c) => (
                  <option key={c} value={c}>
                    {categoryLabels[c]}
                  </option>
                ))}
              </NativeSelect>
            </div>
          </div>
        )}
        {upload.checking && <p className={styles.caption}>{tr('正在解析…')}</p>}
        {result && <ParseResult result={result} />}
      </div>
    </Dialog>
  );
}
