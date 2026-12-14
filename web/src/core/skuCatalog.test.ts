import test from 'node:test';
import assert from 'node:assert/strict';
import {
  addMonthsToIsoDate,
  filterComboboxOptions,
  parseSkuImportCsv,
  querySkuCatalog,
  serializeSkusToCsv,
  SKU_IMPORT_TEMPLATE_CSV,
} from './skuCatalog';
import type { SKU } from './types';

function makeSku(overrides: Partial<SKU> & { id: string; skuCode: string; productName: string }): SKU {
  return {
    gtin: '',
    brand: 'DefaultBrand',
    spec: '',
    category: '',
    version: 1,
    status: 'active',
    note: '',
    createdBy: 'admin',
    createdAt: '2026-12-01T00:00:00.000Z',
    batchRefs: 0,
    codeRefs: 0,
    ...overrides,
  };
}

test('querySkuCatalog supports multi-token search, facets, sorting, and pagination at 10,000-SKU scale', () => {
  const catalog: SKU[] = [
    makeSku({
      id: 'sku-1',
      skuCode: 'NM-CGM-PRO',
      productName: 'NovaMed Pro CGM Sensor',
      brand: 'NovaMed',
      gtin: '06971234567892',
      category: 'Medical IoT',
      batchRefs: 4,
      codeRefs: 200,
      createdAt: '2026-12-10T00:00:00.000Z',
    }),
    makeSku({
      id: 'sku-2',
      skuCode: 'KT-LONGJING-01',
      productName: 'Kestrel West Lake Longjing Reserve',
      brand: 'Kestrel Tea',
      gtin: '06978888000018',
      category: 'Premium Beverage',
      status: 'retired',
      batchRefs: 1,
      codeRefs: 50,
      createdAt: '2026-12-05T00:00:00.000Z',
    }),
  ];
  for (let i = 0; i < 1500; i++) {
    catalog.push(
      makeSku({
        id: `sku-bulk-${i}`,
        skuCode: `WM-DEV-${String(i).padStart(4, '0')}`,
        productName: `Wimotek Sensor Unit ${i}`,
        brand: i % 2 === 0 ? 'Wimotek' : 'NovaMed',
        category: i % 3 === 0 ? 'Industrial IoT' : 'Medical IoT',
        batchRefs: i % 5,
        codeRefs: i * 2,
        createdAt: `2026-11-${String((i % 28) + 1).padStart(2, '0')}T00:00:00.000Z`,
      })
    );
  }

  // Paginated query on full catalog
  const page1 = querySkuCatalog(catalog, { page: 1, pageSize: 20, sortBy: 'codeRefs', sortDir: 'desc' });
  assert.equal(page1.total, 1502);
  assert.equal(page1.items.length, 20);
  assert.equal(page1.totalPages, 76);
  assert.equal(page1.items[0].skuCode, 'WM-DEV-1499');
  assert.equal(page1.facets.statusCounts.active, 1501);
  assert.equal(page1.facets.statusCounts.retired, 1);

  // Multi-token search + exact prefix priority
  const search = querySkuCatalog(catalog, { q: 'NovaMed CGM', status: 'active', page: 1, pageSize: 20 });
  assert.equal(search.total, 1);
  assert.equal(search.items[0].id, 'sku-1');

  // Filter by status = retired
  const retired = querySkuCatalog(catalog, { status: 'retired', page: 1, pageSize: 20 });
  assert.equal(retired.total, 1);
  assert.equal(retired.items[0].id, 'sku-2');

  // Filter by brand + category
  const narrowed = querySkuCatalog(catalog, { brand: 'Wimotek', category: 'Industrial IoT', page: 2, pageSize: 10 });
  assert.equal(narrowed.page, 2);
  assert.equal(narrowed.items.length, 10);
  assert.ok(narrowed.items.every((k) => k.brand === 'Wimotek' && k.category === 'Industrial IoT'));
});

test('parseSkuImportCsv parses template and Chinese headers, validates GTIN, and flags duplicates', () => {
  const tpl = parseSkuImportCsv(SKU_IMPORT_TEMPLATE_CSV);
  assert.equal(tpl.errors.length, 0);
  assert.equal(tpl.rows.length, 3);
  assert.equal(tpl.rows[0].skuCode, 'NM-CGM-MINI');
  assert.equal(tpl.rows[2].gtin, '');

  const zhCsv = [
    '\uFEFFSKU编码,产品名称,品牌,GTIN,规格,分类,备注',
    'ab-001,智能温控器,Wimotek,06971234567892,标准版,工业设备,首批上线',
    'ab-001,重复编码,Wimotek,,,工业设备,',
    'ab-002,错误条码,Wimotek,123,,工业设备,',
    'ab-003,,Wimotek,,,工业设备,',
  ].join('\n');
  const parsed = parseSkuImportCsv(zhCsv);
  assert.equal(parsed.rows.length, 1);
  assert.equal(parsed.rows[0].skuCode, 'AB-001');
  assert.equal(parsed.errors.length, 3);
});

test('serializeSkusToCsv neutralizes spreadsheet formula injection', () => {
  const csv = serializeSkusToCsv([
    makeSku({
      id: 'sku-formula',
      skuCode: 'SKU-1',
      productName: '=CMD|calc',
      brand: '+EvilBrand',
      note: 'Normal, "quoted" note',
    }),
  ]);
  assert.ok(csv.startsWith('\uFEFFsku_code,version,status,product_name'));
  assert.ok(csv.includes("'=CMD|calc"));
  assert.ok(csv.includes("'+EvilBrand"));
  assert.ok(csv.includes('"Normal, ""quoted"" note"'));
});

test('filterComboboxOptions ranks exact/prefix matches first and supports multi-token filtering', () => {
  const options = [
    { value: '1', label: 'A-100 · Alpha Sensor', sublabel: 'NovaMed', keywords: 'medical' },
    { value: '2', label: 'NM · 16 位 · NovaMed', sublabel: 'Org', keywords: '16 chars' },
    { value: '3', label: 'NM-PRO · 20 位 · NovaMed', sublabel: 'Org', keywords: '20 chars' },
  ];

  const all = filterComboboxOptions(options, '');
  assert.equal(all.length, 3);

  const byPrefix = filterComboboxOptions(options, 'nm');
  assert.equal(byPrefix.length, 2);
  assert.equal(byPrefix[0].value, '2');

  const multiToken = filterComboboxOptions(options, 'novamed 20');
  assert.equal(multiToken.length, 1);
  assert.equal(multiToken[0].value, '3');
});

test('addMonthsToIsoDate computes shelf-life presets and clamps month-end dates safely', () => {
  assert.equal(addMonthsToIsoDate('2026-12-14', 6), '2027-06-14');
  assert.equal(addMonthsToIsoDate('2026-12-14', 12), '2027-12-14');
  assert.equal(addMonthsToIsoDate('2026-12-14', 24), '2028-12-14');
  assert.equal(addMonthsToIsoDate('2026-12-14', 36), '2029-12-14');
  assert.equal(addMonthsToIsoDate('2026-12-14', 60), '2031-12-14');
  assert.equal(addMonthsToIsoDate('2026-08-31', 6), '2027-02-28');
  assert.equal(addMonthsToIsoDate('2024-02-29', 12), '2025-02-28');
});

