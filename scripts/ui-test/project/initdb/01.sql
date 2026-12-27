create type durum as enum ('yeni','odendi','iptal');
create table musteri(id serial primary key, ad text not null, eposta text unique, bakiye numeric(20,4), kayit timestamptz default now(), aktif boolean default true, etiketler text[], ayar jsonb);
create table siparis(id bigserial primary key, musteri_id int references musteri(id), durum durum default 'yeni', tutar numeric(12,2), tarih date, buyuk bigint, uid uuid default gen_random_uuid(), notlar text, ham bytea);
insert into musteri(ad,eposta,bakiye,etiketler,ayar) select 'Müşteri '||g, 'm'||g||'@ornek.test', g*1234.5678, array['a','b'||g], jsonb_build_object('sehir', case when g%2=0 then 'İzmir' else 'Iğdır' end,'ic',jsonb_build_object('n',g)) from generate_series(1,500) g;
insert into siparis(musteri_id,durum,tutar,tarih,buyuk,notlar,ham) select 1+g%500,(array['yeni','odendi','iptal'])[1+g%3]::durum,g*1.25,date '2026-01-01'+g%360, 9007199254740993+g, case when g%5=0 then null when g%5=1 then '' else E'çok satırlı\nnot, "tırnak" ve ; '||g end,'\xdeadbeef' from generate_series(1,3000) g;
create view iyi_musteri as select * from musteri where bakiye>100000; create materialized view ozet as select durum,count(*) from siparis group by 1;
create function topla(a int,b int) returns int language sql as 'select a+b'; create index on siparis(tarih);
create table kopya(id int primary key, ad text, tutar numeric(12,2), tarih date, notlar text); create table pk_yok(a int,b text); insert into pk_yok values(1,'x'),(2,null);
create schema ikinci; create table ikinci.musteri(id serial primary key, ad varchar(50), fazla int); create database ikincidb;
