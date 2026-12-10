/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { zodResolver } from '@hookform/resolvers/zod'
import { useEffect, useMemo, useRef } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import * as z from 'zod'

import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'

import {
  SettingsForm,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import { useUpdateOption } from '../hooks/use-update-option'
import { safeNumberFieldProps } from '../utils/numeric-field'

const langfuseSchema = z.object({
  langfuse_setting: z.object({
    enabled: z.boolean(),
    host: z.string().trim().min(1),
    ingestion_version: z.coerce.number().int().min(3).max(4),
    project_id: z.string(),
    public_key: z.string(),
    secret_key: z.string(),
    sample_ratio: z.coerce.number().min(0).max(1),
    include_user_id: z.boolean(),
    capture_content: z.boolean(),
    capture_content_on_error: z.boolean(),
    max_request_bytes: z.coerce.number().int().min(0),
    max_response_bytes: z.coerce.number().int().min(0),
    redact_media: z.boolean(),
    content_budget_mb: z.coerce.number().int().min(0),
    environment: z.string(),
    release: z.string(),
    tags: z.string(),
    batch_timeout_ms: z.coerce.number().int().min(0),
    max_queue_size: z.coerce.number().int().min(0),
  }),
})

type LangfuseFormInput = z.input<typeof langfuseSchema>
type LangfuseFormValues = z.output<typeof langfuseSchema>

type FlatLangfuseDefaults = {
  'langfuse_setting.enabled': boolean
  'langfuse_setting.host': string
  'langfuse_setting.ingestion_version': number
  'langfuse_setting.project_id': string
  'langfuse_setting.sample_ratio': number
  'langfuse_setting.include_user_id': boolean
  'langfuse_setting.capture_content': boolean
  'langfuse_setting.capture_content_on_error': boolean
  'langfuse_setting.max_request_bytes': number
  'langfuse_setting.max_response_bytes': number
  'langfuse_setting.redact_media': boolean
  'langfuse_setting.content_budget_mb': number
  'langfuse_setting.environment': string
  'langfuse_setting.release': string
  'langfuse_setting.tags': string
  'langfuse_setting.batch_timeout_ms': number
  'langfuse_setting.max_queue_size': number
}

type LangfuseSettingsSectionProps = {
  defaultValues: FlatLangfuseDefaults
  /** keyConfigured tells whether the server holds the API keys, which it
   * never sends back. */
  keyConfigured: boolean
}

const buildFormDefaults = (
  defaults: FlatLangfuseDefaults
): LangfuseFormInput => ({
  langfuse_setting: {
    enabled: defaults['langfuse_setting.enabled'],
    host: defaults['langfuse_setting.host'],
    ingestion_version: defaults['langfuse_setting.ingestion_version'],
    project_id: defaults['langfuse_setting.project_id'],
    public_key: '',
    secret_key: '',
    sample_ratio: defaults['langfuse_setting.sample_ratio'],
    include_user_id: defaults['langfuse_setting.include_user_id'],
    capture_content: defaults['langfuse_setting.capture_content'],
    capture_content_on_error:
      defaults['langfuse_setting.capture_content_on_error'],
    max_request_bytes: defaults['langfuse_setting.max_request_bytes'],
    max_response_bytes: defaults['langfuse_setting.max_response_bytes'],
    redact_media: defaults['langfuse_setting.redact_media'],
    content_budget_mb: defaults['langfuse_setting.content_budget_mb'],
    environment: defaults['langfuse_setting.environment'],
    release: defaults['langfuse_setting.release'],
    tags: defaults['langfuse_setting.tags'],
    batch_timeout_ms: defaults['langfuse_setting.batch_timeout_ms'],
    max_queue_size: defaults['langfuse_setting.max_queue_size'],
  },
})

const normalizeDefaults = (
  defaults: FlatLangfuseDefaults
): FlatLangfuseDefaults => ({ ...defaults })

const normalizeFormValues = (
  values: LangfuseFormValues
): FlatLangfuseDefaults => ({
  'langfuse_setting.enabled': values.langfuse_setting.enabled,
  'langfuse_setting.host': values.langfuse_setting.host.trim(),
  'langfuse_setting.ingestion_version':
    values.langfuse_setting.ingestion_version,
  'langfuse_setting.project_id': values.langfuse_setting.project_id.trim(),
  'langfuse_setting.sample_ratio': values.langfuse_setting.sample_ratio,
  'langfuse_setting.include_user_id':
    values.langfuse_setting.include_user_id,
  'langfuse_setting.capture_content':
    values.langfuse_setting.capture_content,
  'langfuse_setting.capture_content_on_error':
    values.langfuse_setting.capture_content_on_error,
  'langfuse_setting.max_request_bytes':
    values.langfuse_setting.max_request_bytes,
  'langfuse_setting.max_response_bytes':
    values.langfuse_setting.max_response_bytes,
  'langfuse_setting.redact_media': values.langfuse_setting.redact_media,
  'langfuse_setting.content_budget_mb':
    values.langfuse_setting.content_budget_mb,
  'langfuse_setting.environment': values.langfuse_setting.environment.trim(),
  'langfuse_setting.release': values.langfuse_setting.release.trim(),
  'langfuse_setting.tags': values.langfuse_setting.tags.trim(),
  'langfuse_setting.batch_timeout_ms':
    values.langfuse_setting.batch_timeout_ms,
  'langfuse_setting.max_queue_size': values.langfuse_setting.max_queue_size,
})

const ENABLED_KEY = 'langfuse_setting.enabled'

export function LangfuseSettingsSection({
  defaultValues,
  keyConfigured,
}: LangfuseSettingsSectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const baselineRef = useRef<FlatLangfuseDefaults>(
    normalizeDefaults(defaultValues)
  )
  const baselineSerializedRef = useRef<string>(
    JSON.stringify(normalizeDefaults(defaultValues))
  )

  const formDefaults = useMemo(
    () => buildFormDefaults(defaultValues),
    [defaultValues]
  )

  const form = useForm<LangfuseFormInput, unknown, LangfuseFormValues>({
    resolver: zodResolver(langfuseSchema),
    defaultValues: formDefaults,
  })

  useResetForm(form, formDefaults)

  useEffect(() => {
    const normalized = normalizeDefaults(defaultValues)
    const serialized = JSON.stringify(normalized)
    if (serialized === baselineSerializedRef.current) return
    baselineRef.current = normalized
    baselineSerializedRef.current = serialized
  }, [defaultValues])

  const enabled = form.watch('langfuse_setting.enabled')
  const ingestionVersion = form.watch('langfuse_setting.ingestion_version')
  const captureContent = form.watch('langfuse_setting.capture_content')

  const onSubmit = async (values: LangfuseFormValues) => {
    const normalized = normalizeFormValues(values)
    const changed = (
      Object.keys(normalized) as Array<keyof FlatLangfuseDefaults>
    ).filter((key) => normalized[key] !== baselineRef.current[key])

    const publicKey = values.langfuse_setting.public_key.trim()
    const secretKey = values.langfuse_setting.secret_key.trim()

    if (changed.length === 0 && !publicKey && !secretKey) {
      toast.info(t('No changes to save'))
      return
    }

    // The keys go first: enabling the export requires the keys to be stored
    // already, so the switch is written last.
    if (publicKey) {
      await updateOption.mutateAsync({
        key: 'langfuse_setting.public_key',
        value: publicKey,
      })
    }
    if (secretKey) {
      await updateOption.mutateAsync({
        key: 'langfuse_setting.secret_key',
        value: secretKey,
      })
    }
    for (const key of changed.filter((key) => key !== ENABLED_KEY)) {
      await updateOption.mutateAsync({ key, value: normalized[key] })
    }
    if (changed.includes(ENABLED_KEY)) {
      await updateOption.mutateAsync({
        key: ENABLED_KEY,
        value: normalized[ENABLED_KEY],
      })
    }

    form.setValue('langfuse_setting.public_key', '')
    form.setValue('langfuse_setting.secret_key', '')
    baselineRef.current = normalized
    baselineSerializedRef.current = JSON.stringify(normalized)
  }

  return (
    <SettingsSection title={t('Langfuse tracing')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
          />
          <p className='text-muted-foreground text-xs'>
            {t(
              'Export model calls to Langfuse as OpenTelemetry traces: one trace per request, one generation per upstream attempt.'
            )}
          </p>

          <div className='grid grid-cols-1 gap-4 md:grid-cols-4'>
            <FormField
              control={form.control}
              name='langfuse_setting.enabled'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Enable Langfuse export')}</FormLabel>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
            <FormField
              control={form.control}
              name='langfuse_setting.ingestion_version'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Langfuse ingestion version')}</FormLabel>
                  <Select
                    items={[
                      { value: '4', label: t('v4 (bearer token)') },
                      { value: '3', label: t('v3 (basic auth)') },
                    ]}
                    value={String(field.value)}
                    onValueChange={(value) => field.onChange(Number(value))}
                    disabled={!enabled}
                  >
                    <FormControl>
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                    </FormControl>
                    <SelectContent alignItemWithTrigger={false}>
                      <SelectGroup>
                        <SelectItem value='4'>
                          {t('v4 (bearer token)')}
                        </SelectItem>
                        <SelectItem value='3'>
                          {t('v3 (basic auth)')}
                        </SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='langfuse_setting.host'
              render={({ field }) => (
                <FormItem className='md:col-span-2'>
                  <FormLabel>{t('Langfuse host')}</FormLabel>
                  <FormControl>
                    <Input
                      placeholder='https://cloud.langfuse.com'
                      {...field}
                      disabled={!enabled}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='langfuse_setting.project_id'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Langfuse project ID')}</FormLabel>
                  <FormControl>
                    <Input {...field} disabled={!enabled || ingestionVersion < 4} />
                  </FormControl>
                  <FormDescription>
                    {t('Required by Langfuse v4.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='langfuse_setting.public_key'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Langfuse public key')}</FormLabel>
                  <FormControl>
                    <Input
                      type='password'
                      autoComplete='off'
                      placeholder={
                        keyConfigured
                          ? t('Stored, leave empty to keep')
                          : t('Not set')
                      }
                      {...field}
                      disabled={!enabled || ingestionVersion >= 4}
                    />
                  </FormControl>
                  <FormDescription>
                    {t('Used by Langfuse v3 only.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='langfuse_setting.secret_key'
              render={({ field }) => (
                <FormItem className='md:col-span-2'>
                  <FormLabel>{t('Langfuse secret key')}</FormLabel>
                  <FormControl>
                    <Input
                      type='password'
                      autoComplete='off'
                      placeholder={
                        keyConfigured
                          ? t('Stored, leave empty to keep')
                          : t('Not set')
                      }
                      {...field}
                      disabled={!enabled}
                    />
                  </FormControl>
                  <FormDescription>
                    {t('The stored key is never sent back to the console.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          </div>

          <div className='grid grid-cols-1 gap-4 md:grid-cols-4'>
            <FormField
              control={form.control}
              name='langfuse_setting.capture_content'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Export prompts and completions')}</FormLabel>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                      disabled={!enabled}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
            <FormField
              control={form.control}
              name='langfuse_setting.capture_content_on_error'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Also export failed requests')}</FormLabel>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                      disabled={!enabled || !captureContent}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
            <FormField
              control={form.control}
              name='langfuse_setting.redact_media'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Replace inline media')}</FormLabel>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                      disabled={!enabled || !captureContent}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
            <FormField
              control={form.control}
              name='langfuse_setting.include_user_id'
              render={({ field }) => (
                <SettingsSwitchItem>
                  <SettingsSwitchContent>
                    <FormLabel>{t('Export user and token names')}</FormLabel>
                  </SettingsSwitchContent>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      onCheckedChange={field.onChange}
                      disabled={!enabled}
                    />
                  </FormControl>
                </SettingsSwitchItem>
              )}
            />
          </div>

          <p className='text-muted-foreground text-xs'>
            {t(
              'Prompts and completions leave this deployment when exported. Turn the export on only for a Langfuse instance you trust.'
            )}
          </p>

          <div className='grid grid-cols-1 gap-4 md:grid-cols-4'>
            <FormField
              control={form.control}
              name='langfuse_setting.max_request_bytes'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Prompt size limit (bytes)')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      step={1024}
                      {...safeNumberFieldProps(field)}
                      disabled={!enabled || !captureContent}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='langfuse_setting.max_response_bytes'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Completion size limit (bytes)')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      step={1024}
                      {...safeNumberFieldProps(field)}
                      disabled={!enabled || !captureContent}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='langfuse_setting.content_budget_mb'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Content budget (MB)')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      step={1}
                      {...safeNumberFieldProps(field)}
                      disabled={!enabled || !captureContent}
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Requests over the budget are exported without content.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='langfuse_setting.sample_ratio'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Sample ratio')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      max={1}
                      step={0.01}
                      {...safeNumberFieldProps(field)}
                      disabled={!enabled}
                    />
                  </FormControl>
                  <FormDescription>
                    {t('The share of traces to export, from 0 to 1.')}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='langfuse_setting.environment'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Environment')}</FormLabel>
                  <FormControl>
                    <Input {...field} disabled={!enabled} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='langfuse_setting.release'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Release')}</FormLabel>
                  <FormControl>
                    <Input {...field} disabled={!enabled} />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='langfuse_setting.tags'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Trace tags')}</FormLabel>
                  <FormControl>
                    <Input {...field} disabled={!enabled} />
                  </FormControl>
                  <FormDescription>{t('Comma separated.')}</FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='langfuse_setting.batch_timeout_ms'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Export delay (ms)')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      step={100}
                      {...safeNumberFieldProps(field)}
                      disabled={!enabled}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
            <FormField
              control={form.control}
              name='langfuse_setting.max_queue_size'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Export queue size')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      step={1}
                      {...safeNumberFieldProps(field)}
                      disabled={!enabled}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          </div>
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
