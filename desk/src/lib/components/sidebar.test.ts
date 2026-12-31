import { describe, it, expect } from "vitest";
import { activeLinks, hasDashboard, systemDoctypes } from "./sidebar";
import type { Boot } from "$lib/boot.svelte";

function bootWith(roles: string[]): Boot {
  return {
    user: "ana@x.com",
    roles,
    userDoc: null,
    lang: "pt-BR",
    langs: [],
    apps: [],
    workspaces: [],
    doctypes: {
      User: { label: "Usuário", app: "core", icon: "user", module: "Core" },
      Role: { label: "Papel", app: "core", icon: "shield", module: "Core" },
      Imovel: { label: "Imóvel", app: "alugueis", icon: "building", module: "Alugueis" },
    },
    reports: {},
    site: { name: "test", currency: "BRL", timezone: "UTC", dev: true, scheduler: false, version: "0.1.0" },
    loaded: Date.now(),
  };
}

describe("systemDoctypes", () => {
  it("lists the core doctypes for a System Manager, sorted", () => {
    expect(systemDoctypes(bootWith(["All", "System Manager"])).map(([n]) => n)).toEqual(["Role", "User"]);
  });

  it("gives an ordinary user nothing — the group is an administration shortcut", () => {
    expect(systemDoctypes(bootWith(["All", "Gestor"]))).toEqual([]);
  });

  it("leaves an app's own doctypes to its workspace", () => {
    expect(systemDoctypes(bootWith(["System Manager"])).map(([n]) => n)).not.toContain("Imovel");
  });

  it("survives being asked before the boot payload arrived", () => {
    expect(systemDoctypes(null)).toEqual([]);
  });
});

describe("activeLinks", () => {
  const names = {
    workspaces: [
      { name: "Purchasing", label: "Purchasing", app: "purchasing", sidebar: [] },
      { name: "Human Resources", label: "HR", app: "hr", sidebar: [] },
    ],
    doctypes: { "Purchase Order": { app: "purchasing" }, "Supplier Invoice": { app: "purchasing" }, Organization: { app: "base" }, Representative: { app: "purchasing" } },
  };
  const lit = (url: string, hrefs: string[]) => {
    const { pathname, search } = new URL(url, "http://x");
    return [...activeLinks({ pathname, search }, hrefs, names)];
  };
  const home = "/app/Purchasing";
  const orders = "/app/Purchasing/PurchaseOrder";
  const pending = "/app/Purchase%20Order?workflow_state=Pending%20Approval";
  const suppliers = "/app/Purchasing/Organization?supplier_role=Head%20Office";
  const reps = "/app/Purchasing/Representative";
  const returns = "/app/Supplier%20Invoice?kind=Supplier%20Return";
  const transit = "/app/Supplier%20Invoice?status=In%20Transit&kind=Goods";
  const menu = [home, orders, pending, suppliers, reps, returns, transit];

  it("lights a DocType link on its list and its forms", () => {
    expect(lit(reps, menu)).toEqual([reps]);
    expect(lit(reps + "/REP-1", menu)).toEqual([reps]);
    expect(lit("/app/Purchasing/RepresentativeGroup", menu)).toEqual([]);
  });

  it("lights a filtered link on its list, whatever the list adds to the URL", () => {
    expect(lit("/app/Purchasing/Organization?supplier_role=Head+Office&page_size=50", menu)).toEqual([suppliers]);
  });

  it("lights the only link to a path on its forms and without its filter", () => {
    expect(lit("/app/Purchasing/Organization/ORG-1", menu)).toEqual([suppliers]);
    expect(lit("/app/Purchasing/Organization?page_size=50", menu)).toEqual([suppliers]);
  });

  it("lights the filtered link over the plain one, and the plain one elsewhere", () => {
    expect(lit("/app/Purchasing/PurchaseOrder?workflow_state=Pending+Approval", menu)).toEqual([pending]);
    expect(lit(orders, menu)).toEqual([orders]);
    expect(lit("/app/Purchasing/PurchaseOrder?workflow_state=Draft", menu)).toEqual([orders]);
    expect(lit(orders + "/PO-1", menu)).toEqual([orders]);
  });

  it("tells several filtered links apart, and lights none when it cannot", () => {
    expect(lit("/app/Purchasing/SupplierInvoice?kind=Supplier+Return", menu)).toEqual([returns]);
    expect(lit("/app/Purchasing/SupplierInvoice?kind=Goods&status=In+Transit", menu)).toEqual([transit]);
    expect(lit("/app/Purchasing/SupplierInvoice?kind=Goods", menu)).toEqual([]);
    expect(lit("/app/Purchasing/SupplierInvoice/INV-1", menu)).toEqual([]);
  });

  it("lights the workspace dashboard only on the dashboard", () => {
    expect(lit("/app/Purchasing", menu)).toEqual([home]);
    expect(lit("/app/purchasing/", menu)).toEqual([home]);
    expect(lit("/app/Purchasing", ["/app/workspace/Purchasing"])).toEqual(["/app/workspace/Purchasing"]);
    expect(lit(reps, ["/app/workspace/Purchasing"])).toEqual([]);
    expect(lit("/app/Human%20Resources", ["/app/HumanResources"])).toEqual(["/app/HumanResources"]);
    expect(lit("/app/HumanResources/Course", ["/app/HumanResources"])).toEqual([]);
  });

  it("matches encoded names and pages that are not a DocType's", () => {
    expect(lit("/app/Purchasing/Configura%C3%A7%C3%A3o", ["/app/Purchasing/Configura%C3%A7%C3%A3o"])).toHaveLength(1);
    expect(lit("/app/todo?status=Open", ["/app/notifications", "/app/todo"])).toEqual(["/app/todo"]);
  });

  it("survives being asked before the boot payload arrived", () => {
    expect([...activeLinks({ pathname: reps, search: "" }, [reps], null)]).toEqual([reps]);
  });
});

describe("hasDashboard", () => {
  it("is false for a workspace that only lists its sidebar", () => {
    expect(hasDashboard({ name: "A", sidebar: [{ doctype: "Task" }] })).toBe(false);
    expect(hasDashboard({ name: "A", numberCards: [], charts: [], shortcuts: [], links: [] })).toBe(false);
  });
  it("is true as soon as the page holds one block", () => {
    for (const k of ["numberCards", "charts", "shortcuts", "links"]) expect(hasDashboard({ name: "A", [k]: [{}] })).toBe(true);
  });
});
