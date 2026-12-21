import { z } from "zod";

export const e164PhoneSchema = z
  .string()
  .trim()
  .regex(/^\+[1-9]\d{6,14}$/, "Número de telemóvel internacional inválido (ex: +351912345678)");

export const hexColorSchema = z
  .string()
  .trim()
  .regex(/^#[0-9A-Fa-f]{6}$/, "Cor hexadecimal inválida (ex: #124D40)");

export const createBookingSchema = z.object({
  serviceIds: z.array(z.string().uuid()).min(1, "Selecione pelo menos um serviço"),
  professionalId: z.string().uuid().nullable(),
  startsAt: z.string().datetime({ offset: true }),
  customerName: z
    .string()
    .trim()
    .min(2, "Introduza o seu nome")
    .max(120, "Nome demasiado longo"),
  customerPhone: e164PhoneSchema,
  customerEmail: z
    .string()
    .trim()
    .email("E-mail inválido")
    .optional()
    .or(z.literal("")),
  marketingOptIn: z.boolean().default(false),
});

export const adminLoginSchema = z.object({
  email: z.string().trim().email("E-mail inválido"),
  password: z.string().min(8, "A palavra-passe deve ter pelo menos 8 caracteres"),
});

export const tenantBrandingSchema = z.object({
  primaryColor: hexColorSchema,
  primaryDarkColor: hexColorSchema,
  primaryLightColor: hexColorSchema,
  backgroundColor: hexColorSchema,
  surfaceColor: hexColorSchema,
  logoUrl: z.string().url().optional().or(z.literal("")),
  coverPhotoUrl: z.string().url().optional().or(z.literal("")),
});

export type CreateBookingInput = z.infer<typeof createBookingSchema>;
export type AdminLoginInput = z.infer<typeof adminLoginSchema>;
export type TenantBrandingInput = z.infer<typeof tenantBrandingSchema>;
