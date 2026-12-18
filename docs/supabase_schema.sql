-- bubble-ai-kit isolated schema for Supabase Postgres (testeazycode project)
-- Provisions tables, indexes, private server-secret verification, and RLS policies.

create schema if not exists bubblekit_internal;

create table if not exists bubblekit_internal.app_config (
  key text primary key,
  secret_hash text not null,
  updated_at timestamptz not null default now()
);

revoke all on schema bubblekit_internal from public, anon, authenticated;
revoke all on all tables in schema bubblekit_internal from public, anon, authenticated;

create or replace function bubblekit_internal.verify_server_secret()
returns boolean
language plpgsql
security definer
set search_path = ''
as $$
declare
  provided text;
  expected_hash text;
begin
  provided := coalesce(current_setting('request.headers', true)::jsonb ->> 'x-bubblekit-server-secret', '');
  if provided = '' then
    return false;
  end if;

  select secret_hash into expected_hash
  from bubblekit_internal.app_config
  where key = 'server_secret'
  limit 1;

  if expected_hash is null then
    return false;
  end if;

  return encode(extensions.digest(convert_to(provided, 'UTF8'), 'sha256'), 'hex') = expected_hash;
end;
$$;

create table if not exists public.bubblekit_schemas (
  id uuid primary key default gen_random_uuid(),
  session_key text not null,
  slug text not null,
  name text not null,
  description text not null default '',
  version integer not null default 1,
  status text not null default 'DRAFT' check (status in ('DRAFT', 'PUBLISHED')),
  system_prompt text not null default '',
  fields_json jsonb not null default '[]'::jsonb,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (session_key, slug)
);

create table if not exists public.bubblekit_tenant_usage (
  id uuid primary key default gen_random_uuid(),
  session_key text not null,
  app_id text not null,
  user_id text not null,
  plan text not null check (plan in ('free', 'pro', 'enterprise')),
  usage_date date not null default current_date,
  requests_used integer not null default 0,
  tokens_used integer not null default 0,
  updated_at timestamptz not null default now(),
  unique (session_key, app_id, user_id, usage_date)
);

create table if not exists public.bubblekit_logs (
  id uuid primary key default gen_random_uuid(),
  session_key text not null,
  app_id text not null,
  user_id text not null,
  plan text not null,
  schema_slug text not null,
  provider text not null,
  model text not null,
  status text not null check (status in ('OK', 'REPAIRED', 'ERROR', 'QUOTA_EXCEEDED')),
  pii_masked_count integer not null default 0,
  repairs_applied jsonb not null default '[]'::jsonb,
  latency_ms integer not null default 0,
  input_tokens integer not null default 0,
  output_tokens integer not null default 0,
  error_code text not null default '',
  created_at timestamptz not null default now()
);

create table if not exists public.bubblekit_rate_limits (
  id uuid primary key default gen_random_uuid(),
  scope_key text not null,
  window_bucket text not null,
  hit_count integer not null default 0,
  updated_at timestamptz not null default now(),
  unique (scope_key, window_bucket)
);

create index if not exists idx_bubblekit_schemas_session on public.bubblekit_schemas (session_key, updated_at desc);
create index if not exists idx_bubblekit_usage_lookup on public.bubblekit_tenant_usage (session_key, app_id, user_id, usage_date);
create index if not exists idx_bubblekit_logs_session on public.bubblekit_logs (session_key, created_at desc);

alter table public.bubblekit_schemas enable row level security;
alter table public.bubblekit_tenant_usage enable row level security;
alter table public.bubblekit_logs enable row level security;
alter table public.bubblekit_rate_limits enable row level security;

drop policy if exists bubblekit_schemas_server_only on public.bubblekit_schemas;
create policy bubblekit_schemas_server_only on public.bubblekit_schemas
  for all to anon, authenticated
  using (bubblekit_internal.verify_server_secret())
  with check (bubblekit_internal.verify_server_secret());

drop policy if exists bubblekit_tenant_usage_server_only on public.bubblekit_tenant_usage;
create policy bubblekit_tenant_usage_server_only on public.bubblekit_tenant_usage
  for all to anon, authenticated
  using (bubblekit_internal.verify_server_secret())
  with check (bubblekit_internal.verify_server_secret());

drop policy if exists bubblekit_logs_server_only on public.bubblekit_logs;
create policy bubblekit_logs_server_only on public.bubblekit_logs
  for all to anon, authenticated
  using (bubblekit_internal.verify_server_secret())
  with check (bubblekit_internal.verify_server_secret());

drop policy if exists bubblekit_rate_limits_server_only on public.bubblekit_rate_limits;
create policy bubblekit_rate_limits_server_only on public.bubblekit_rate_limits
  for all to anon, authenticated
  using (bubblekit_internal.verify_server_secret())
  with check (bubblekit_internal.verify_server_secret());

create or replace function public.bubblekit_consume_quota(
  p_session_key text,
  p_app_id text,
  p_user_id text,
  p_plan text,
  p_daily_limit integer,
  p_tokens integer
)
returns table (
  requests_used integer,
  tokens_used integer,
  allowed boolean
)
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_today date := (now() at time zone 'utc')::date;
  v_req integer;
  v_tok integer;
begin
  if not bubblekit_internal.verify_server_secret() then
    raise exception 'unauthorized' using errcode = '42501';
  end if;

  insert into public.bubblekit_tenant_usage (
    session_key, app_id, user_id, plan, usage_date, requests_used, tokens_used, updated_at
  )
  values (
    p_session_key, p_app_id, p_user_id, p_plan, v_today, 0, 0, now()
  )
  on conflict (session_key, app_id, user_id, usage_date) do nothing;

  select u.requests_used, u.tokens_used
  into v_req, v_tok
  from public.bubblekit_tenant_usage u
  where u.session_key = p_session_key
    and u.app_id = p_app_id
    and u.user_id = p_user_id
    and u.usage_date = v_today
  for update;

  if v_req >= p_daily_limit then
    return query select v_req, v_tok, false;
    return;
  end if;

  update public.bubblekit_tenant_usage u
  set requests_used = u.requests_used + 1,
      tokens_used = u.tokens_used + greatest(p_tokens, 0),
      plan = p_plan,
      updated_at = now()
  where u.session_key = p_session_key
    and u.app_id = p_app_id
    and u.user_id = p_user_id
    and u.usage_date = v_today
  returning u.requests_used, u.tokens_used into v_req, v_tok;

  return query select v_req, v_tok, true;
end;
$$;

create or replace function public.bubblekit_check_rate_limit(
  p_scope_key text,
  p_window_bucket text,
  p_max_per_minute integer
)
returns boolean
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_hits integer;
begin
  if not bubblekit_internal.verify_server_secret() then
    raise exception 'unauthorized' using errcode = '42501';
  end if;

  insert into public.bubblekit_rate_limits (scope_key, window_bucket, hit_count, updated_at)
  values (p_scope_key, p_window_bucket, 1, now())
  on conflict (scope_key, window_bucket)
  do update set hit_count = public.bubblekit_rate_limits.hit_count + 1,
                updated_at = now()
  returning hit_count into v_hits;

  return v_hits <= p_max_per_minute;
end;
$$;
